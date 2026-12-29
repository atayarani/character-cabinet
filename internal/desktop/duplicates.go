package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

const maxComparisonImports = 1000

type DuplicateScanResult struct {
	Groups                   []store.DuplicateGroup `json:"groups"`
	DuplicateReviewSupported bool                   `json:"duplicate_review_supported"`
	DuplicateMergeSupported  bool                   `json:"duplicate_merge_supported"`
}

type DuplicateFieldDiff struct {
	Label  string `json:"label"`
	ValueA string `json:"value_a"`
	ValueB string `json:"value_b"`
	Raw    bool   `json:"raw,omitempty"`
}

type DuplicateLorebook struct {
	ID             string `json:"id"`
	Title          string `json:"title,omitempty"`
	PinnedRevision *int64 `json:"pinned_revision,omitempty"`
	Revision       int64  `json:"revision"`
	Error          string `json:"error,omitempty"`
}

type DuplicateImport struct {
	ID               string `json:"id"`
	Kind             string `json:"kind"`
	Asset            string `json:"asset"`
	ImportedAt       int64  `json:"imported_at"`
	Site             string `json:"site,omitempty"`
	URL              string `json:"url,omitempty"`
	RemoteID         string `json:"remote_id,omitempty"`
	Filename         string `json:"filename,omitempty"`
	LorebookID       string `json:"lorebook_id,omitempty"`
	LorebookRevision *int64 `json:"lorebook_revision,omitempty"`
}

type DuplicateArdiaReceipt struct {
	SourceID        string `json:"source_id"`
	CopiedAt        int64  `json:"copied_at"`
	MetadataChanged bool   `json:"metadata_changed"`
}

type DuplicateCardSide struct {
	ID               string                 `json:"id"`
	Title            string                 `json:"title"`
	CoverAsset       string                 `json:"cover_asset,omitempty"`
	CreatedAt        int64                  `json:"created_at"`
	UpdatedAt        int64                  `json:"updated_at"`
	EditVersion      string                 `json:"edit_version"`
	Tags             []string               `json:"tags"`
	PrivateNote      string                 `json:"private_note,omitempty"`
	HasPrivateNote   bool                   `json:"has_private_note,omitempty"`
	HasMetadata      bool                   `json:"has_metadata"`
	Lorebook         *DuplicateLorebook     `json:"lorebook,omitempty"`
	GalleryAssets    []string               `json:"gallery_assets"`
	Imports          []DuplicateImport      `json:"imports"`
	ImportsTruncated bool                   `json:"imports_truncated,omitempty"`
	ImportsError     string                 `json:"imports_error,omitempty"`
	ArdiaReceipt     *DuplicateArdiaReceipt `json:"ardia_receipt,omitempty"`
	ArdiaError       string                 `json:"ardia_error,omitempty"`
}

type DuplicateComparison struct {
	StateToken          string               `json:"state_token,omitempty"`
	CardA               DuplicateCardSide    `json:"card_a"`
	CardB               DuplicateCardSide    `json:"card_b"`
	Classification      string               `json:"classification"`
	MatchReason         string               `json:"match_reason"`
	CoverEqual          bool                 `json:"cover_equal"`
	DocumentEqual       bool                 `json:"document_equal"`
	TagsOnlyDifference  bool                 `json:"tags_only_difference"`
	IdenticalFields     []string             `json:"identical_fields"`
	DocumentDiffs       []DuplicateFieldDiff `json:"document_diffs"`
	MetadataConflict    bool                 `json:"metadata_conflict"`
	MetadataNote        string               `json:"metadata_note,omitempty"`
	PrivateNoteConflict bool                 `json:"private_note_conflict"`
	MetadataDiffs       []DuplicateFieldDiff `json:"metadata_diffs"`
	LorebookConflict    bool                 `json:"lorebook_conflict"`
	LorebookNote        string               `json:"lorebook_note,omitempty"`
	ArdiaChecked        bool                 `json:"ardia_checked"`
	ArdiaConflict       bool                 `json:"ardia_conflict"`
	ArdiaNote           string               `json:"ardia_note,omitempty"`
	GalleryShared       []string             `json:"gallery_shared"`
	GalleryOnlyA        []string             `json:"gallery_only_a"`
	GalleryOnlyB        []string             `json:"gallery_only_b"`
	SharedOriginals     []string             `json:"shared_originals"`
	ProvenanceNote      string               `json:"provenance_note"`
	LossyOrAmbiguous    bool                 `json:"lossy_or_ambiguous,omitempty"`
}

func (l *Library) ScanDuplicates(ctx context.Context) (DuplicateScanResult, error) {
	groups, err := l.client.ScanDuplicates(ctx)
	if err != nil {
		return DuplicateScanResult{}, formatDuplicateScanError(err)
	}
	return DuplicateScanResult{
		Groups:                   groups,
		DuplicateReviewSupported: l.client.SupportsDuplicateReview(),
		DuplicateMergeSupported:  l.client.SupportsDuplicateMerge(),
	}, nil
}

func formatDuplicateScanError(err error) error {
	var httpErr *libraryclient.HTTPError
	switch {
	case errors.As(err, &httpErr) && httpErr.Status == http.StatusNotFound:
		return errors.New("This companion does not support duplicate review. Restart the companion with the current build.")
	case errors.As(err, &httpErr) && httpErr.Status == http.StatusRequestEntityTooLarge:
		return errors.New("This library exceeds the duplicate scan limit (32 MiB working/retained memory, 256 MiB streamed data, 100,000 pairs, or 16 MiB response). No partial results were shown.")
	case strings.Contains(err.Error(), "companion JSON response is too large"):
		return errors.New("The duplicate scan response exceeded the 16 MiB client limit. No partial results were shown.")
	case errors.Is(err, libraryclient.ErrUnavailable):
		return errors.New("The companion is unavailable. Check that it is running and try again.")
	default:
		return err
	}
}

func (l *Library) CompareDuplicateCards(ctx context.Context, idA, idB string) (DuplicateComparison, error) {
	if idA == "" || idB == "" || idA == idB {
		return DuplicateComparison{}, errors.New("select two different cards to compare")
	}
	var before store.DuplicateMergePreview
	if l.client.SupportsDuplicateMerge() {
		first, _, err := l.loadDuplicateSide(ctx, idA)
		if err != nil {
			return DuplicateComparison{}, err
		}
		second, _, err := l.loadDuplicateSide(ctx, idB)
		if err != nil {
			return DuplicateComparison{}, err
		}
		cover := ""
		if first.CoverAsset != nil {
			cover = *first.CoverAsset
		} else if second.CoverAsset != nil {
			cover = *second.CoverAsset
		}
		before, err = l.client.PreviewDuplicateMerge(ctx, idA, idB, cover)
		if err != nil {
			return DuplicateComparison{}, err
		}
	}
	cardA, sideA, err := l.loadDuplicateSide(ctx, idA)
	if err != nil {
		return DuplicateComparison{}, err
	}
	cardB, sideB, err := l.loadDuplicateSide(ctx, idB)
	if err != nil {
		return DuplicateComparison{}, err
	}
	comparison := compareDuplicateCardValues(cardA, sideA, cardB, sideB, l.client.SupportsDuplicateReview())
	if l.client.SupportsDuplicateMerge() {
		after, err := l.client.PreviewDuplicateMerge(ctx, idA, idB, before.CoverAsset)
		if err != nil {
			return DuplicateComparison{}, err
		}
		if before.PairStateToken == "" || before.PairStateToken != after.PairStateToken {
			return DuplicateComparison{}, errors.New("The cards changed during comparison. Rescan and compare them again.")
		}
		comparison.StateToken = before.PairStateToken
	}
	return comparison, nil
}

func (l *Library) loadDuplicateSide(ctx context.Context, id string) (store.Card, DuplicateCardSide, error) {
	card, err := l.client.GetCard(ctx, id)
	if err != nil {
		var httpErr *libraryclient.HTTPError
		if errors.As(err, &httpErr) && httpErr.Status == http.StatusNotFound {
			return store.Card{}, DuplicateCardSide{}, fmt.Errorf("card %s no longer exists; rescan the library", id)
		}
		return store.Card{}, DuplicateCardSide{}, err
	}
	cover := ""
	if card.CoverAsset != nil {
		cover = *card.CoverAsset
	}
	tags := card.Tags
	if tags == nil {
		tags = []string{}
	}
	gallery := card.GalleryAssets
	if gallery == nil {
		gallery = []string{}
	}
	side := DuplicateCardSide{
		ID:            card.ID,
		Title:         card.Title,
		CoverAsset:    cover,
		CreatedAt:     card.CreatedAt,
		UpdatedAt:     card.UpdatedAt,
		EditVersion:   card.EditVersion,
		Tags:          tags,
		HasMetadata:   len(card.Metadata) > 0,
		GalleryAssets: gallery,
		Imports:       []DuplicateImport{},
	}
	if card.Lorebook != nil {
		lore := &DuplicateLorebook{
			ID:             card.Lorebook.ID,
			PinnedRevision: card.Lorebook.PinnedRevision,
			Revision:       card.Lorebook.Revision,
		}
		if book, err := l.client.GetLorebook(ctx, card.Lorebook.ID, &card.Lorebook.Revision); err != nil {
			lore.Error = err.Error()
		} else {
			lore.Title = book.Title
		}
		side.Lorebook = lore
	}
	for offset := 0; offset < maxComparisonImports; offset += 200 {
		batch, err := l.client.ListImports(ctx, id, 200, offset)
		if err != nil {
			side.ImportsError = err.Error()
			break
		}
		for _, imp := range batch {
			entry := DuplicateImport{
				ID:               imp.ID,
				Kind:             imp.Kind,
				Asset:            imp.Asset,
				ImportedAt:       imp.ImportedAt,
				LorebookRevision: imp.LorebookRevision,
			}
			if imp.LorebookID != nil {
				entry.LorebookID = *imp.LorebookID
			}
			var src struct {
				Site     string `json:"site"`
				URL      string `json:"url"`
				RemoteID string `json:"remote_id"`
				Filename string `json:"filename"`
			}
			if json.Unmarshal(imp.Source, &src) == nil {
				entry.Site, entry.URL, entry.RemoteID, entry.Filename = src.Site, src.URL, src.RemoteID, src.Filename
			}
			side.Imports = append(side.Imports, entry)
		}
		if len(batch) < 200 {
			break
		}
		if offset+200 >= maxComparisonImports {
			side.ImportsTruncated = true
		}
	}
	if l.client.SupportsDuplicateReview() {
		receipt, err := l.client.GetArdiaReceiptByCard(ctx, id)
		if err != nil {
			side.ArdiaError = err.Error()
		} else if receipt != nil {
			metaChanged := false
			if len(card.Metadata) > 0 || len(receipt.Metadata) > 0 {
				cur, errA := dupCanonical(string(card.Metadata), false)
				orig, errB := dupCanonical(string(receipt.Metadata), false)
				metaChanged = len(card.Metadata) == 0 || len(receipt.Metadata) == 0 || errA != nil || errB != nil || cur != orig
			}
			side.ArdiaReceipt = &DuplicateArdiaReceipt{
				SourceID:        receipt.SourceID,
				CopiedAt:        receipt.CopiedAt,
				MetadataChanged: metaChanged,
			}
		}
	}
	return card, side, nil
}

func compareDuplicateCardValues(cardA store.Card, sideA DuplicateCardSide, cardB store.Card, sideB DuplicateCardSide, ardiaChecked bool) DuplicateComparison {
	cmp := DuplicateComparison{
		CardA:           sideA,
		CardB:           sideB,
		CoverEqual:      sideA.CoverAsset == sideB.CoverAsset,
		IdenticalFields: []string{},
		DocumentDiffs:   []DuplicateFieldDiff{},
		MetadataDiffs:   []DuplicateFieldDiff{},
		GalleryShared:   []string{},
		GalleryOnlyA:    []string{},
		GalleryOnlyB:    []string{},
		SharedOriginals: []string{},
		ArdiaChecked:    ardiaChecked,
	}

	rawDocA, rawDocB := string(cardA.Document), string(cardB.Document)
	canonDocA, errDocA := dupCanonical(rawDocA, false)
	canonDocB, errDocB := dupCanonical(rawDocB, false)
	canonKeyA, errKeyA := dupCanonical(rawDocA, true)
	canonKeyB, errKeyB := dupCanonical(rawDocB, true)
	docEqual := errDocA == nil && errDocB == nil && canonDocA == canonDocB
	keyEqual := errKeyA == nil && errKeyB == nil && canonKeyA == canonKeyB
	cmp.DocumentEqual = docEqual
	cmp.TagsOnlyDifference = !docEqual && keyEqual

	switch {
	case docEqual && cmp.CoverEqual:
		cmp.Classification = "exact"
		cmp.MatchReason = "Complete working documents (including tags) and cover asset bytes are identical."
	case keyEqual && docEqual && !cmp.CoverEqual:
		cmp.Classification = "near"
		cmp.MatchReason = "Complete working documents (including tags) are identical, but cover asset bytes differ."
	case keyEqual && !docEqual && cmp.CoverEqual:
		cmp.Classification = "near"
		cmp.MatchReason = "Working documents match except for tags. Cover asset bytes are identical."
	case keyEqual && !docEqual && !cmp.CoverEqual:
		cmp.Classification = "near"
		cmp.MatchReason = "Working documents match except for tags, and cover asset bytes differ."
	default:
		cmp.Classification = "different"
		cmp.MatchReason = "Working documents differ outside tags (for example, character text, greetings, prompts, or extensions). These cards no longer match the scan."
	}

	diffDocument(&cmp, rawDocA, rawDocB)
	diffMetadata(&cmp, cardA.Metadata, cardB.Metadata)
	diffLorebooks(&cmp, sideA.Lorebook, sideB.Lorebook)
	diffArdia(&cmp, sideA, sideB, ardiaChecked)
	cmp.GalleryShared, cmp.GalleryOnlyA, cmp.GalleryOnlyB = diffOrderedSets(sideA.GalleryAssets, sideB.GalleryAssets)
	diffProvenance(&cmp, sideA, sideB)
	return cmp
}

func diffOrderedSets(a, b []string) (shared, onlyA, onlyB []string) {
	shared, onlyA, onlyB = []string{}, []string{}, []string{}
	setA, setB := map[string]bool{}, map[string]bool{}
	for _, item := range a {
		setA[item] = true
	}
	for _, item := range b {
		setB[item] = true
	}
	seen := map[string]bool{}
	for _, item := range a {
		if seen[item] {
			continue
		}
		seen[item] = true
		if setB[item] {
			shared = append(shared, item)
		} else {
			onlyA = append(onlyA, item)
		}
	}
	seen = map[string]bool{}
	for _, item := range b {
		if seen[item] {
			continue
		}
		seen[item] = true
		if !setA[item] {
			onlyB = append(onlyB, item)
		}
	}
	return shared, onlyA, onlyB
}

func diffProvenance(cmp *DuplicateComparison, a, b DuplicateCardSide) {
	if a.ImportsError != "" || b.ImportsError != "" {
		cmp.ProvenanceNote = "Import history could not be loaded for one or both cards. Provenance comparison is incomplete."
		return
	}
	var assetsA, assetsB []string
	for _, imp := range a.Imports {
		if imp.Kind == "card" && imp.Asset != "" {
			assetsA = append(assetsA, imp.Asset)
		}
	}
	for _, imp := range b.Imports {
		if imp.Kind == "card" && imp.Asset != "" {
			assetsB = append(assetsB, imp.Asset)
		}
	}
	shared, onlyA, onlyB := diffOrderedSets(assetsA, assetsB)
	cmp.SharedOriginals = shared
	trunc := ""
	if a.ImportsTruncated || b.ImportsTruncated {
		trunc = " Import history was truncated at 1,000 receipts."
	}
	switch {
	case len(assetsA) == 0 && len(assetsB) == 0:
		cmp.ProvenanceNote = "Neither card has a card import receipt. Missing provenance does not mean the original files match." + trunc
	case len(assetsA) == 0 || len(assetsB) == 0:
		cmp.ProvenanceNote = "Only one card has card import receipts. Missing provenance does not mean the original files match." + trunc
	case len(shared) > 0 && len(onlyA) == 0 && len(onlyB) == 0:
		cmp.ProvenanceNote = "Both cards reference the same original file asset(s)." + trunc
	case len(shared) > 0:
		cmp.ProvenanceNote = "Cards share at least one original file asset, but also have different original file receipts." + trunc
	default:
		cmp.ProvenanceNote = "Cards have different original file assets." + trunc
	}
}

func diffLorebooks(cmp *DuplicateComparison, a, b *DuplicateLorebook) {
	switch {
	case a == nil && b == nil:
		return
	case a == nil || b == nil:
		cmp.LorebookNote = "Only one card has a linked lorebook. A merge preserves that link."
	case a.ID != b.ID:
		cmp.LorebookConflict = true
		cmp.LorebookNote = "Cards link to different lorebooks."
	case (a.PinnedRevision == nil) != (b.PinnedRevision == nil):
		cmp.LorebookConflict = true
		cmp.LorebookNote = "Cards use different lorebook link modes (pinned revision versus follows latest)."
	case a.PinnedRevision != nil && *a.PinnedRevision != *b.PinnedRevision:
		cmp.LorebookConflict = true
		cmp.LorebookNote = fmt.Sprintf("Cards are pinned to different lorebook revisions (%d versus %d).", *a.PinnedRevision, *b.PinnedRevision)
	case a.Revision != b.Revision:
		cmp.LorebookConflict = true
		cmp.LorebookNote = fmt.Sprintf("Cards resolve to different lorebook revisions (%d versus %d).", a.Revision, b.Revision)
	}
}

func diffArdia(cmp *DuplicateComparison, a, b DuplicateCardSide, checked bool) {
	if !checked {
		cmp.ArdiaNote = "This companion does not report duplicate_review capability. Legacy Ardia migration receipts were not checked."
		return
	}
	if a.ArdiaError != "" || b.ArdiaError != "" {
		cmp.ArdiaConflict = true
		cmp.ArdiaNote = "Could not check legacy Ardia migration receipts for one or both cards."
		return
	}
	switch {
	case a.ArdiaReceipt != nil && b.ArdiaReceipt != nil:
		cmp.ArdiaConflict = true
		cmp.ArdiaNote = "Both cards have legacy Ardia migration receipts. Each receipt ties its source ID to a card ID and original migration snapshot."
	case a.ArdiaReceipt != nil || b.ArdiaReceipt != nil:
		cmp.ArdiaNote = "One card has a legacy Ardia migration receipt. A merge preserves the receipt and original snapshot."
	}
}

var dupFieldLabels = map[string]string{
	"name":                      "Name",
	"char_name":                 "Name (legacy char_name)",
	"description":               "Description",
	"char_persona":              "Description (legacy char_persona)",
	"personality":               "Personality",
	"scenario":                  "Scenario",
	"world_scenario":            "Scenario (legacy world_scenario)",
	"first_mes":                 "First message",
	"char_greeting":             "First message (legacy char_greeting)",
	"alternate_greetings":       "Alternate greetings",
	"mes_example":               "Example messages",
	"example_dialogue":          "Example messages (legacy example_dialogue)",
	"creator_notes":             "Creator notes",
	"system_prompt":             "System prompt",
	"post_history_instructions": "Post-history instructions",
	"creator":                   "Creator",
	"character_version":         "Card version",
	"tags":                      "Tags",
	"extensions":                "Extensions",
	"spec":                      "Card spec",
	"spec_version":              "Spec version",
	"privateNote":               "Private note",
	"importSource":              "Import source",
	"importSourceUrl":           "Import source URL",
	"sourceFileName":            "Source file name",
}

func dupLabel(key string) string {
	if label, ok := dupFieldLabels[key]; ok {
		return label
	}
	return key
}

func diffDocument(cmp *DuplicateComparison, rawA, rawB string) {
	if dupLossyUnicode(rawA) || dupLossyUnicode(rawB) {
		cmp.LossyOrAmbiguous = true
		if rawA != rawB {
			cmp.DocumentDiffs = append(cmp.DocumentDiffs, DuplicateFieldDiff{
				Label: "Raw document JSON (non-standard Unicode)", ValueA: rawA, ValueB: rawB, Raw: true,
			})
		} else {
			cmp.IdenticalFields = append(cmp.IdenticalFields, "Complete raw document")
		}
		return
	}
	objA, okA := parseDupObject(rawA)
	objB, okB := parseDupObject(rawB)
	if !okA || !okB || hasRepeatedKey(objA) || hasRepeatedKey(objB) {
		cmp.LossyOrAmbiguous = true
		if cmp.DocumentEqual {
			cmp.IdenticalFields = append(cmp.IdenticalFields, "Complete document")
		} else {
			cmp.DocumentDiffs = append(cmp.DocumentDiffs, DuplicateFieldDiff{
				Label: "Raw document JSON (repeated or ambiguous keys)", ValueA: rawA, ValueB: rawB, Raw: true,
			})
		}
		return
	}
	mapA, mapB := toMemberMap(objA), toMemberMap(objB)
	rawDataA, hasDataA := mapA["data"]
	rawDataB, hasDataB := mapB["data"]
	if hasDataA && hasDataB {
		dataObjA, okDA := parseDupObject(encodeDupValue(rawDataA))
		dataObjB, okDB := parseDupObject(encodeDupValue(rawDataB))
		if okDA && okDB && !hasRepeatedKey(dataObjA) && !hasRepeatedKey(dataObjB) {
			topSame := true
			for _, k := range sortedUnionKeys(mapA, mapB) {
				if k == "data" {
					continue
				}
				encA, encB := encodedOrMissing(mapA, k), encodedOrMissing(mapB, k)
				if encA != encB {
					topSame = false
					cmp.DocumentDiffs = append(cmp.DocumentDiffs, DuplicateFieldDiff{
						Label: dupLabel(k), ValueA: formatDupDisplay(mapA, k), ValueB: formatDupDisplay(mapB, k), Raw: isNonString(mapA, mapB, k),
					})
				}
			}
			if topSame && len(mapA) > 1 {
				cmp.IdenticalFields = append(cmp.IdenticalFields, "Envelope fields")
			}
			diffObjectFields(cmp, toMemberMap(dataObjA), toMemberMap(dataObjB), true)
			return
		}
	}
	diffObjectFields(cmp, mapA, mapB, !hasDataA && !hasDataB)
}

func diffObjectFields(cmp *DuplicateComparison, mapA, mapB map[string]any, skipPlainTags bool) {
	for _, k := range sortedUnionKeys(mapA, mapB) {
		encA, encB := encodedOrMissing(mapA, k), encodedOrMissing(mapB, k)
		if encA == encB {
			if k != "tags" {
				cmp.IdenticalFields = append(cmp.IdenticalFields, dupLabel(k))
			}
			continue
		}
		if k == "tags" && skipPlainTags && isStringSlice(mapA[k]) && isStringSlice(mapB[k]) {
			continue
		}
		cmp.DocumentDiffs = append(cmp.DocumentDiffs, DuplicateFieldDiff{
			Label: dupLabel(k), ValueA: formatDupDisplay(mapA, k), ValueB: formatDupDisplay(mapB, k), Raw: isNonString(mapA, mapB, k),
		})
	}
}

func diffMetadata(cmp *DuplicateComparison, metaA, metaB json.RawMessage) {
	presentA, presentB := len(metaA) > 0, len(metaB) > 0
	rawA, rawB := string(metaA), string(metaB)
	canonA, errA := "", error(nil)
	canonB, errB := "", error(nil)
	if presentA {
		canonA, errA = dupCanonical(rawA, false)
	}
	if presentB {
		canonB, errB = dupCanonical(rawB, false)
	}
	cmp.MetadataConflict = presentA != presentB || errA != nil || errB != nil || canonA != canonB

	noteA, hasNoteA := extractPrivateNote(rawA)
	noteB, hasNoteB := extractPrivateNote(rawB)
	cmp.CardA.PrivateNote, cmp.CardA.HasPrivateNote = noteA, hasNoteA
	cmp.CardB.PrivateNote, cmp.CardB.HasPrivateNote = noteB, hasNoteB
	cmp.PrivateNoteConflict = hasNoteA != hasNoteB || noteA != noteB

	if !cmp.MetadataConflict {
		return
	}
	if (presentA && dupLossyUnicode(rawA)) || (presentB && dupLossyUnicode(rawB)) {
		cmp.LossyOrAmbiguous = true
		cmp.MetadataNote = "Private metadata contains non-standard Unicode and differs."
		cmp.MetadataDiffs = append(cmp.MetadataDiffs, DuplicateFieldDiff{
			Label: "Raw private metadata JSON", ValueA: rawA, ValueB: rawB, Raw: true,
		})
		return
	}
	objA, okA := dupObject(nil), true
	objB, okB := dupObject(nil), true
	if presentA {
		objA, okA = parseDupObject(rawA)
	}
	if presentB {
		objB, okB = parseDupObject(rawB)
	}
	if !okA || !okB || hasRepeatedKey(objA) || hasRepeatedKey(objB) {
		cmp.LossyOrAmbiguous = true
		cmp.MetadataNote = "Private metadata contains repeated or ambiguous keys and differs."
		cmp.MetadataDiffs = append(cmp.MetadataDiffs, DuplicateFieldDiff{
			Label: "Raw private metadata JSON", ValueA: rawA, ValueB: rawB, Raw: true,
		})
		return
	}
	mapA, mapB := toMemberMap(objA), toMemberMap(objB)
	for _, k := range sortedUnionKeys(mapA, mapB) {
		if k == "privateNote" && cmp.PrivateNoteConflict {
			continue
		}
		if encodedOrMissing(mapA, k) != encodedOrMissing(mapB, k) {
			cmp.MetadataDiffs = append(cmp.MetadataDiffs, DuplicateFieldDiff{
				Label: dupLabel(k), ValueA: formatDupDisplay(mapA, k), ValueB: formatDupDisplay(mapB, k), Raw: isNonString(mapA, mapB, k),
			})
		}
	}
	if presentA != presentB && len(cmp.MetadataDiffs) == 0 && !cmp.PrivateNoteConflict {
		cmp.MetadataNote = "One card has a private metadata object and the other does not."
	}
}

func extractPrivateNote(raw string) (string, bool) {
	if raw == "" || dupLossyUnicode(raw) {
		return "", false
	}
	obj, ok := parseDupObject(raw)
	if !ok || hasRepeatedKey(obj) {
		return "", false
	}
	for _, member := range obj {
		if member.name == "privateNote" {
			s, ok := member.value.(string)
			return s, ok && strings.TrimSpace(s) != ""
		}
	}
	return "", false
}

// Lossless JSON helpers matching internal/store/duplicates.go (preserving repeated keys,
// large integers via json.Number, and unpaired Unicode surrogates).
type dupMember struct {
	name  string
	value any
}
type dupObject []dupMember

func dupLossyUnicode(raw string) bool {
	if !utf8.ValidString(raw) {
		return true
	}
	inString := false
	for i := 0; i < len(raw); i++ {
		switch {
		case raw[i] == '"':
			inString = !inString
		case inString && raw[i] == '\\':
			i++
			if i >= len(raw) || raw[i] != 'u' || i+4 >= len(raw) {
				continue
			}
			value, err := strconv.ParseUint(raw[i+1:i+5], 16, 16)
			if err != nil {
				continue
			}
			i += 4
			if value >= 0xdc00 && value <= 0xdfff {
				return true
			}
			if value >= 0xd800 && value <= 0xdbff {
				if i+6 >= len(raw) || raw[i+1:i+3] != `\u` {
					return true
				}
				low, err := strconv.ParseUint(raw[i+3:i+7], 16, 16)
				if err != nil || low < 0xdc00 || low > 0xdfff {
					return true
				}
				i += 6
			}
		}
	}
	return false
}

func decodeDupJSON(dec *json.Decoder) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}
	switch delim {
	case '{':
		obj := dupObject{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			name, ok := key.(string)
			if !ok {
				return nil, fmt.Errorf("invalid object key")
			}
			value, err := decodeDupJSON(dec)
			if err != nil {
				return nil, err
			}
			obj = append(obj, dupMember{name, value})
		}
		_, err = dec.Token()
		return obj, err
	case '[':
		values := []any{}
		for dec.More() {
			value, err := decodeDupJSON(dec)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		_, err = dec.Token()
		return values, err
	default:
		return nil, fmt.Errorf("unexpected JSON delimiter %q", delim)
	}
}

func sortDupObject(value any) any {
	switch v := value.(type) {
	case dupObject:
		out := make(dupObject, len(v))
		for i, member := range v {
			out[i] = dupMember{member.name, sortDupObject(member.value)}
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].name < out[j].name })
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = sortDupObject(item)
		}
		return out
	default:
		return v
	}
}

func writeDupJSON(out *bytes.Buffer, value any) error {
	switch v := value.(type) {
	case dupObject:
		out.WriteByte('{')
		for i, member := range v {
			if i > 0 {
				out.WriteByte(',')
			}
			key, err := json.Marshal(member.name)
			if err != nil {
				return err
			}
			out.Write(key)
			out.WriteByte(':')
			if err := writeDupJSON(out, member.value); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	case []any:
		out.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := writeDupJSON(out, item); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		out.Write(raw)
	}
	return nil
}

func encodeDupValue(value any) string {
	var buf bytes.Buffer
	_ = writeDupJSON(&buf, sortDupObject(value))
	return buf.String()
}

func parseDupObject(raw string) (dupObject, bool) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	value, err := decodeDupJSON(dec)
	if err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	obj, ok := value.(dupObject)
	return obj, ok
}

func dupCanonical(raw string, removeTags bool) (string, error) {
	if dupLossyUnicode(raw) {
		if !json.Valid([]byte(raw)) {
			return "", fmt.Errorf("invalid JSON")
		}
		return "\x00" + raw, nil
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	value, err := decodeDupJSON(dec)
	if err != nil {
		return "", err
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("extra JSON value")
		}
		return "", err
	}
	value = sortDupObject(value)
	if removeTags {
		obj, ok := value.(dupObject)
		if !ok {
			return "", fmt.Errorf("document is not an object")
		}
		dataIndex, dataCount := -1, 0
		for i, member := range obj {
			if member.name == "data" {
				dataIndex = i
				dataCount++
			}
		}
		if dataCount <= 1 {
			fields := obj
			if dataCount == 1 {
				fields, ok = obj[dataIndex].value.(dupObject)
				if !ok {
					return "", fmt.Errorf("document data is not an object")
				}
			}
			tagIndex, tagCount := -1, 0
			for i, member := range fields {
				if member.name == "tags" {
					tagIndex = i
					tagCount++
				}
			}
			if tagCount == 1 {
				fields = append(fields[:tagIndex], fields[tagIndex+1:]...)
				if dataCount == 1 {
					obj[dataIndex].value = fields
				} else {
					value = fields
				}
			}
		}
	}
	var encoded bytes.Buffer
	if err := writeDupJSON(&encoded, value); err != nil {
		return "", err
	}
	return "\x01" + encoded.String(), nil
}

func hasRepeatedKey(obj dupObject) bool {
	seen := map[string]bool{}
	for _, member := range obj {
		if seen[member.name] {
			return true
		}
		seen[member.name] = true
	}
	return false
}

func toMemberMap(obj dupObject) map[string]any {
	out := make(map[string]any, len(obj))
	for _, member := range obj {
		out[member.name] = member.value
	}
	return out
}

func sortedUnionKeys(a, b map[string]any) []string {
	keys := make([]string, 0, len(a)+len(b))
	seen := map[string]bool{}
	for k := range a {
		seen[k] = true
		keys = append(keys, k)
	}
	for k := range b {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

func encodedOrMissing(m map[string]any, k string) string {
	v, ok := m[k]
	if !ok {
		return "\x00missing"
	}
	return "\x01" + encodeDupValue(v)
}

func formatDupDisplay(m map[string]any, k string) string {
	v, ok := m[k]
	if !ok {
		return "(absent)"
	}
	if s, ok := v.(string); ok {
		return s
	}
	if list, ok := v.([]any); ok && isStringSlice(list) {
		items := make([]string, len(list))
		for i, item := range list {
			items[i] = item.(string)
		}
		return strings.Join(items, "\n")
	}
	var indented bytes.Buffer
	if err := json.Indent(&indented, []byte(encodeDupValue(v)), "", "  "); err == nil {
		return indented.String()
	}
	return encodeDupValue(v)
}

func isNonString(a, b map[string]any, k string) bool {
	for _, m := range []map[string]any{a, b} {
		v, ok := m[k]
		if !ok {
			continue
		}
		if _, ok := v.(string); !ok {
			return true
		}
	}
	return false
}

func isStringSlice(v any) bool {
	if v == nil {
		return true
	}
	list, ok := v.([]any)
	if !ok {
		return false
	}
	for _, item := range list {
		if _, ok := item.(string); !ok {
			return false
		}
	}
	return true
}
