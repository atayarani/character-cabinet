package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atayarani/character-cabinet/internal/store"
)

func TestCompanionConversationCredentials(t *testing.T) {
	root := t.TempDir()
	data, config := filepath.Join(root, "library"), filepath.Join(root, "config")
	db, err := store.Create(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, data, config, port, "", "", "", false) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("companion: %v", err)
		}
	}()
	archivePath := filepath.Join(config, "archive-token")
	var archive, general []byte
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		archive, err = os.ReadFile(archivePath)
		if err == nil {
			general, err = os.ReadFile(filepath.Join(config, "pairing-token"))
		}
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal("credentials not created", err)
	}
	info, err := os.Stat(archivePath)
	if err != nil || info.Mode().Perm() != 0600 || bytes.Equal(archive, general) {
		t.Fatal("archive credential is not private and separate")
	}
	url := "http://" + net.JoinHostPort("127.0.0.1", strings.TrimPrefix(listener.Addr().String(), "127.0.0.1:")) + "/v1/conversations"
	send := func(method, path string, token []byte) (int, []byte) {
		req, err := http.NewRequest(method, url+path, strings.NewReader(`{"source":"test","source_ref":"fixture","messages":[{"speaker":"user","revisions":[{"text":"synthetic"}]}]}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, body
	}
	if status, _ := send("POST", "", general); status != http.StatusUnauthorized {
		t.Fatalf("general credential write: %d", status)
	}
	status, body := send("POST", "", archive)
	if status != http.StatusCreated {
		t.Fatalf("archive credential write: %d", status)
	}
	var conversation store.Conversation
	if err := json.Unmarshal(body, &conversation); err != nil || conversation.ID == "" {
		t.Fatalf("invalid archive response: %v", err)
	}
	if status, _ := send("GET", "/"+conversation.ID, general); status != http.StatusUnauthorized {
		t.Fatalf("general credential read: %d", status)
	}
	if status, _ := send("GET", "/"+conversation.ID, archive); status != http.StatusOK {
		t.Fatalf("archive credential read: %d", status)
	}
}
