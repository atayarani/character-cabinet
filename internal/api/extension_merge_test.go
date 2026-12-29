package api

import (
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"

	"github.com/atayarani/character-cabinet/internal/store"
)

func TestExtensionRefreshAfterMerge(t *testing.T) {
	extension := os.Getenv("CABINET_EXTENSION_DIR")
	if extension == "" {
		t.Skip("set CABINET_EXTENSION_DIR to the extension source directory")
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	const testToken = "ttttttttttttttttttttttttttttttttttttttttttt"
	server := httptest.NewUnstartedServer(New(db, listener.Addr().String(), "chrome-extension://test", testToken, nil))
	server.Listener.Close()
	server.Listener = listener
	server.Start()
	defer server.Close()
	cmd := exec.Command("node", "testdata/extension_merge.mjs")
	cmd.Env = append(os.Environ(), "CABINET_TEST_URL="+server.URL, "CABINET_TEST_TOKEN="+testToken, "CABINET_EXTENSION_DIR="+extension)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("extension refresh check: %v\n%s", err, output)
	} else {
		t.Logf("%s", output)
	}
}
