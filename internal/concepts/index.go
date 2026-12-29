// Package concepts indexes working card text with an optional local model.
package concepts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/atayarani/character-cabinet/internal/store"
	"golang.org/x/net/html"
)

const (
	prefix     = "task: sentence similarity | query: "
	dimensions = 768
	tokenLimit = 8192
	batch      = 24
	interval   = 15 * time.Second
	cacheLimit = 128 << 20
)

var (
	roles         = regexp.MustCompile(`(?i)\{\{\s*(char|user)\s*\}\}`)
	markdownLinks = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]+\)`)
	markdownMarks = strings.NewReplacer("*", "", "`", "", "~", "")
)

type Index struct {
	db                       *store.Store
	cachePath, binary, model string
	mu                       sync.RWMutex
	cards                    []entry
}

type entry struct {
	card                       store.CardSummary
	textKey, rawKey, duplicate string
	vector                     []float32
}

func New(db *store.Store, dataDir, binary, model string) *Index {
	return &Index{db: db, cachePath: filepath.Join(dataDir, "concept-vectors.json"), binary: binary, model: model}
}

func normalize(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
func hash(s string) string      { digest := sha256.Sum256([]byte(s)); return hex.EncodeToString(digest[:]) }

func plain(text string) string {
	var out strings.Builder
	z := html.NewTokenizer(strings.NewReader(text))
	var skip string
	for {
		typ := z.Next()
		switch typ {
		case html.ErrorToken:
			return strings.Join(strings.Fields(markdownMarks.Replace(markdownLinks.ReplaceAllString(out.String(), "$1"))), " ")
		case html.TextToken:
			if skip == "" {
				out.Write(z.Text())
			}
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			tag, _ := z.TagName()
			if typ == html.EndTagToken && skip == string(tag) {
				skip = ""
			}
			if typ == html.StartTagToken && (string(tag) == "script" || string(tag) == "style") {
				skip = string(tag)
			}
			out.WriteByte(' ')
		}
	}
}

func replaceName(text, name string) string {
	if name = strings.TrimSpace(name); name == "" || len(name) > 512 {
		return text
	}
	find := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(name))
	var out strings.Builder
	start := 0
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' }
	for _, match := range find.FindAllStringIndex(text, -1) {
		left, _ := utf8.DecodeLastRuneInString(text[:match[0]])
		right, _ := utf8.DecodeRuneInString(text[match[1]:])
		if word(left) || word(right) {
			continue
		}
		out.WriteString(text[start:match[0]])
		out.WriteString("the character")
		start = match[1]
	}
	if start == 0 {
		return text
	}
	out.WriteString(text[start:])
	return out.String()
}

func input(card store.ConceptSource) (text, rawKey string) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(card.Document, &fields) != nil {
		return "", ""
	}
	var wrapped map[string]json.RawMessage
	if json.Unmarshal(fields["data"], &wrapped) == nil && wrapped != nil {
		fields = wrapped
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			var value string
			if json.Unmarshal(fields[k], &value) == nil && strings.TrimSpace(value) != "" {
				return value
			}
		}
		return ""
	}
	raw := plain(strings.Join([]string{get("description", "char_persona"), get("personality"), get("scenario", "world_scenario")}, " "))
	if raw == "" {
		return "", ""
	}
	// Bound tokenizer requests even for very large source documents.
	if len(raw) > 256<<10 {
		raw = strings.ToValidUTF8(raw[:256<<10], "")
	}
	text = replaceName(raw, card.Title)
	if name := get("name", "char_name"); !strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(card.Title)) {
		text = replaceName(text, name)
	}
	text = roles.ReplaceAllStringFunc(text, func(match string) string {
		if strings.Contains(strings.ToLower(match), "user") {
			return "the other person"
		}
		return "the character"
	})
	return prefix + text, hash(normalize(raw))
}

type cache struct {
	Version string
	Vectors map[string][]float32
}

func loadCache(path, version string) cache {
	fresh := cache{version, make(map[string][]float32)}
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > cacheLimit {
		return fresh
	}
	f, err := os.Open(path)
	if err != nil {
		return fresh
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > cacheLimit {
		return fresh
	}
	var data cache
	if json.NewDecoder(io.LimitReader(f, cacheLimit)).Decode(&data) != nil || data.Version != version || data.Vectors == nil {
		return fresh
	}
	for key, vector := range data.Vectors {
		if !unitVector(vector) {
			delete(data.Vectors, key)
		}
	}
	return data
}

func saveCache(path string, data cache) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".concept-vectors-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func vectorNorm(v []float32) float64 {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	return math.Sqrt(sum)
}

func unitVector(v []float32) bool {
	return len(v) == dimensions && math.Abs(vectorNorm(v)-1) < 0.001
}

func (i *Index) Run(ctx context.Context) {
	if info, err := os.Stat(i.model); err != nil || !info.Mode().IsRegular() {
		log.Print("Similar concepts: the configured model must be a regular file")
		return
	}
	file, err := os.Open(i.model)
	if err != nil {
		log.Print("Similar concepts: cannot open the configured model")
		return
	}
	digest := sha256.New()
	_, err = io.Copy(digest, file)
	file.Close()
	if err != nil {
		log.Print("Similar concepts: cannot read the configured model")
		return
	}
	data := loadCache(i.cachePath, "v1:"+i.db.LibraryID()+":"+hex.EncodeToString(digest.Sum(nil)))
	var model *runner
	defer func() {
		if model != nil {
			model.close()
		}
	}()
	for ctx.Err() == nil {
		more, dirty, err := i.refresh(ctx, data.Vectors, func(ctx context.Context, text string) ([]float32, error) {
			if model == nil {
				var err error
				model, err = startRunner(ctx, i.binary, i.model)
				if err != nil {
					return nil, err
				}
			}
			return model.embed(ctx, text)
		})
		if dirty && saveCache(i.cachePath, data) != nil {
			log.Print("Similar concepts: cannot save the vector cache")
		}
		if err == nil && more {
			continue
		}
		if model != nil {
			model.close()
			model = nil
		}
		if err != nil && ctx.Err() == nil {
			log.Print("Similar concepts: local indexing unavailable; will retry")
		}
		select {
		case <-ctx.Done():
		case <-time.After(interval):
		}
	}
}

// refresh publishes only vectors for cards and text present in the current snapshot.
// Limit each batch so edits and deletes become visible during the initial build.
func (i *Index) refresh(ctx context.Context, vectors map[string][]float32, embed func(context.Context, string) ([]float32, error)) (more, dirty bool, err error) {
	cards, err := i.db.ConceptSources(ctx)
	if err != nil {
		return false, false, err
	}
	next := make([]entry, 0, len(cards))
	needed := make(map[string]bool, len(cards))
	var added int
	for _, card := range cards {
		text, raw := input(card)
		if text == "" {
			continue
		}
		key := hash(text)
		needed[key] = true
		vector := vectors[key]
		if vector == nil && added < batch && err == nil && ctx.Err() == nil {
			vector, err = embed(ctx, text)
			if err == nil && !unitVector(vector) {
				err = errVector
			}
			if err == nil {
				vectors[key] = vector
				dirty = true
				added++
			} else {
				vector = nil
			}
		}
		if vector == nil {
			more = true
			continue
		}
		next = append(next, entry{card.CardSummary, key, raw, duplicateKey(card.CardSummary), vector})
	}
	for key := range vectors {
		if !needed[key] {
			delete(vectors, key)
			dirty = true
		}
	}
	i.mu.Lock()
	i.cards = next
	i.mu.Unlock()
	return more, dirty, err
}

func duplicateKey(card store.CardSummary) string {
	tags := make([]string, 0, len(card.Tags))
	for _, tag := range card.Tags {
		tags = append(tags, normalize(tag))
	}
	slices.Sort(tags)
	key, _ := json.Marshal(append([]string{normalize(card.Title)}, slices.Compact(tags)...))
	return string(key)
}

func (i *Index) Similar(id string) []store.CardSummary {
	out := []store.CardSummary{}
	i.mu.RLock()
	indexed := i.cards
	i.mu.RUnlock()
	sources, err := i.db.ConceptSources(context.Background())
	if err != nil {
		return out
	}
	current := make(map[string]store.ConceptSource, len(sources))
	for _, card := range sources {
		current[card.ID] = card
	}
	cards := make([]entry, 0, len(indexed))
	for _, e := range indexed {
		card, ok := current[e.card.ID]
		if !ok {
			continue
		}
		text, raw := input(card)
		if text == "" || hash(text) != e.textKey {
			continue
		}
		e.rawKey = raw
		e.duplicate = duplicateKey(card.CardSummary)
		e.card = card.CardSummary
		e.card.Tags = []string{} // Do not return tags as reasons for text matches.
		cards = append(cards, e)
	}
	pos := slices.IndexFunc(cards, func(e entry) bool { return e.card.ID == id })
	if pos < 0 {
		return out
	}
	source := cards[pos]
	type match struct {
		entry
		score float64
	}
	ranked := make([]match, 0, len(cards))
	for _, e := range cards {
		if e.card.ID == id || e.textKey == source.textKey || e.rawKey == source.rawKey || e.duplicate == source.duplicate {
			continue
		}
		var sum float64
		for j, val := range source.vector {
			sum += float64(val) * float64(e.vector[j])
		}
		ranked = append(ranked, match{e, sum})
	}
	slices.SortFunc(ranked, func(a, b match) int {
		if a.score > b.score {
			return -1
		}
		if a.score < b.score {
			return 1
		}
		if n := strings.Compare(normalize(a.card.Title), normalize(b.card.Title)); n != 0 {
			return n
		}
		return strings.Compare(a.card.ID, b.card.ID)
	})
	for _, m := range ranked {
		out = append(out, m.card)
		if len(out) == 24 {
			break
		}
	}
	return out
}
