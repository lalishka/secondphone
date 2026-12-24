package relay_test

import (
	"bufio"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/sweetheart-dev/secondphone/relay/server"
)

// The brake: phones ask before they start a file transfer. Either file turns
// it on, the owner's or the one the month's amount makes.
func TestFilesPageSaysWhetherTheRelayCarriesFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "files-off")
	h := startRelayWith(t, server.Config{FilesOffFile: path})
	says := func() string {
		t.Helper()
		c, err := h.dialTLS(control)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if _, err := c.Write([]byte("GET /files HTTP/1.0\r\nHost: " + control + "\r\n\r\n")); err != nil {
			t.Fatal(err)
		}
		return bodyOf(t, c)
	}
	if got := says(); got != "on\n" {
		t.Fatalf("without a file: %q", got)
	}
	for _, file := range []string{path, path + ".month"} {
		if err := os.WriteFile(file, nil, 0644); err != nil {
			t.Fatal(err)
		}
		if got := says(); got != "off\n" {
			t.Fatalf("with %s: %q", filepath.Base(file), got)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	if got := says(); got != "on\n" {
		t.Fatalf("after both are gone: %q", got)
	}
}

func bodyOf(t *testing.T, c io.Reader) string {
	t.Helper()
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return string(raw)
}
