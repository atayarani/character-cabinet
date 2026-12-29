package desktop_test

import (
	"encoding/json"
	"testing"

	"github.com/atayarani/character-cabinet/internal/libraryclient"
)

func TestDuplicateMergeThroughDesktop(t *testing.T) {
	library, _, _ := desktopFixture(t)
	ctx := t.Context()
	a, err := library.CreateCard(ctx, libraryclient.NewCard{Document: json.RawMessage(`{"name":"Synthetic","tags":["a"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	b, err := library.CreateCard(ctx, libraryclient.NewCard{Document: json.RawMessage(`{"name":"Synthetic","tags":["a","b"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	scan, err := library.ScanDuplicates(ctx)
	if err != nil || !scan.DuplicateMergeSupported || len(scan.Groups) != 1 {
		t.Fatalf("scan: %+v %v", scan, err)
	}
	comparison, err := library.CompareDuplicateCards(ctx, a.ID, b.ID)
	if err != nil || comparison.StateToken == "" {
		t.Fatalf("comparison: %+v %v", comparison, err)
	}
	preview, err := library.PreviewDuplicateMerge(ctx, b.ID, a.ID, "")
	if err != nil || preview.PairStateToken != comparison.StateToken || len(preview.Tags) != 2 || len(preview.BlockedReasons) != 0 {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	if _, err := library.MergeDuplicateCards(ctx, a.ID, b.ID, "", "stale"); err == nil {
		t.Fatal("stale merge accepted")
	}
	if _, err := library.MergeDuplicateCards(ctx, a.ID, b.ID, "", preview.StateToken); err == nil {
		t.Fatal("a preview for the opposite survivor was accepted")
	}
	preview, err = library.PreviewDuplicateMerge(ctx, a.ID, b.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.MergeDuplicateCards(ctx, a.ID, b.ID, "", preview.StateToken); err != nil {
		t.Fatal(err)
	}
	scan, err = library.ScanDuplicates(ctx)
	if err != nil || len(scan.Groups) != 0 {
		t.Fatalf("scan after merge: %+v %v", scan, err)
	}
	card, err := library.GetCard(ctx, a.ID)
	if err != nil || len(card.Tags) != 2 {
		t.Fatalf("survivor: %+v %v", card, err)
	}
	if _, err := library.GetCard(ctx, b.ID); err == nil {
		t.Fatal("merged card remains")
	}
}
