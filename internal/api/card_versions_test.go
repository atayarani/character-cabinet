package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/atayarani/character-cabinet/internal/store"
)

func TestCardVersionsAPIAndReadOnly(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := New(db, host, origin, token, nil)

	health := request(h, http.MethodGet, "/v1/health", token, origin, "", "")
	if health.Code != http.StatusOK || !bytes.Contains(health.Body.Bytes(), []byte(`"card_versions":1`)) {
		t.Fatalf("health missing card_versions: %d %s", health.Code, health.Body)
	}

	// Create v1.
	v1Body := `{"source":{"site":"wyvern","url":"https://app.wyvern.chat/characters/v1","remote_id":"w1"},"document":{"spec":"chara_card_v3","data":{"name":"API Card","description":"v1"}}}`
	res := request(h, http.MethodPost, "/v1/site-imports", token, origin, "application/json", v1Body)
	if res.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", res.Code, res.Body)
	}
	var created store.SiteImportResult
	if err := json.Unmarshal(res.Body.Bytes(), &created); err != nil || created.Result != "created" || created.Version != 1 || created.Duplicate {
		t.Fatalf("created payload = %+v, %v", created, err)
	}

	// Repeat unchanged save.
	dup := request(h, http.MethodPost, "/v1/site-imports", token, origin, "application/json", v1Body)
	if dup.Code != http.StatusOK {
		t.Fatalf("unchanged = %d %s", dup.Code, dup.Body)
	}
	var unchanged store.SiteImportResult
	if err := json.Unmarshal(dup.Body.Bytes(), &unchanged); err != nil || unchanged.Result != "unchanged" || unchanged.Version != 1 || !unchanged.Duplicate {
		t.Fatalf("unchanged payload = %+v, %v", unchanged, err)
	}

	// New upstream version v2.
	v2Body := `{"source":{"site":"wyvern","url":"https://app.wyvern.chat/characters/v1","remote_id":"w1"},"document":{"spec":"chara_card_v3","data":{"name":"API Card","description":"v2"}}}`
	upd := request(h, http.MethodPost, "/v1/site-imports", token, origin, "application/json", v2Body)
	if upd.Code != http.StatusCreated {
		t.Fatalf("version_saved = %d %s", upd.Code, upd.Body)
	}
	var saved store.SiteImportResult
	if err := json.Unmarshal(upd.Body.Bytes(), &saved); err != nil || saved.Result != "version_saved" || saved.Version != 2 || saved.Duplicate {
		t.Fatalf("version_saved payload = %+v, %v", saved, err)
	}

	// List and get version.
	listRes := request(h, http.MethodGet, "/v1/cards/"+created.CardID+"/versions", token, origin, "", "")
	if listRes.Code != http.StatusOK {
		t.Fatalf("list = %d %s", listRes.Code, listRes.Body)
	}
	var list store.CardVersionList
	if err := json.Unmarshal(listRes.Body.Bytes(), &list); err != nil || len(list.Versions) != 2 || !list.UpdateAvailable {
		t.Fatalf("list payload = %+v, %v", list, err)
	}
	getRes := request(h, http.MethodGet, "/v1/cards/"+created.CardID+"/versions/2", token, origin, "", "")
	if getRes.Code != http.StatusOK {
		t.Fatalf("get v2 = %d %s", getRes.Code, getRes.Body)
	}
	var ver store.CardVersion
	if err := json.Unmarshal(getRes.Body.Bytes(), &ver); err != nil || ver.Version != 2 || ver.StateToken == "" {
		t.Fatalf("get v2 payload = %+v, %v", ver, err)
	}

	// Stale token rejected with 409.
	stale := request(h, http.MethodPost, "/v1/cards/"+created.CardID+"/versions/2/apply", token, origin, "application/json", `{"state_token":"stale"}`)
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale apply = %d %s", stale.Code, stale.Body)
	}

	// Valid apply succeeds and creates checkpoint v3.
	body, _ := json.Marshal(store.ApplyCardVersionRequest{StateToken: ver.StateToken})
	appRes := request(h, http.MethodPost, "/v1/cards/"+created.CardID+"/versions/2/apply", token, origin, "application/json", string(body))
	if appRes.Code != http.StatusOK {
		t.Fatalf("apply = %d %s", appRes.Code, appRes.Body)
	}
	var applied store.ApplyCardVersionResult
	if err := json.Unmarshal(appRes.Body.Bytes(), &applied); err != nil || applied.CheckpointVersion == nil || *applied.CheckpointVersion != 3 || applied.Card.UpdateAvailable {
		t.Fatalf("apply payload = %+v, %v", applied, err)
	}

	// Read-only companion allows reads and blocks apply / site-imports.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := store.OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ro.Close() })
	roAPI := New(ro, host, origin, token, nil)
	if got := request(roAPI, http.MethodGet, "/v1/cards/"+created.CardID+"/versions", token, origin, "", ""); got.Code != http.StatusOK {
		t.Fatalf("ro list = %d %s", got.Code, got.Body)
	}
	if got := request(roAPI, http.MethodGet, "/v1/cards/"+created.CardID+"/versions/2", token, origin, "", ""); got.Code != http.StatusOK {
		t.Fatalf("ro get = %d %s", got.Code, got.Body)
	}
	if got := request(roAPI, http.MethodPost, "/v1/cards/"+created.CardID+"/versions/1/apply", token, origin, "application/json", string(body)); got.Code != http.StatusForbidden {
		t.Fatalf("ro apply = %d %s", got.Code, got.Body)
	}
	if got := request(roAPI, http.MethodPost, "/v1/site-imports", token, origin, "application/json", v2Body); got.Code != http.StatusForbidden {
		t.Fatalf("ro site-imports = %d %s", got.Code, got.Body)
	}
}
