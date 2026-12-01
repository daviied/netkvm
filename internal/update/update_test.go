package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		l, c string
		want bool
	}{
		{"0.2.0", "0.1.0", true}, {"0.1.0", "0.1.0", false}, {"0.1.0", "0.2.0", false},
		{"1.0.0", "0.9.9", true}, {"0.1.10", "0.1.9", true}, {"0.2.0", "dev", false},
		{"v0.3.0", "0.2.5", true},
	}
	for _, c := range cases {
		if got := Newer(c.l, c.c); got != c.want {
			t.Errorf("Newer(%q,%q)=%v", c.l, c.c, got)
		}
	}
}

func TestDownloadVerifiesChecksum(t *testing.T) {
	body := []byte("installer-bytes")
	sum := sha256.Sum256(body)
	good := hex.EncodeToString(sum[:])
	sums := good
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.deb":
			w.Write(body)
		case "/SHA256SUMS":
			fmt.Fprintf(w, "%s  a.deb\n", sums)
		}
	}))
	defer srv.Close()
	rel := &Release{Version: "9.9.9", Assets: map[string]string{"a.deb": srv.URL + "/a.deb", "SHA256SUMS": srv.URL + "/SHA256SUMS"}}
	dir := t.TempDir()
	p, err := Download(context.Background(), rel, "a.deb", dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != string(body) {
		t.Fatal("content")
	}
	sums = "00" + good[2:]
	if _, err := Download(context.Background(), rel, "a.deb", dir); err == nil {
		t.Fatal("bad checksum accepted")
	}
	delete(rel.Assets, "SHA256SUMS")
	if _, err := Download(context.Background(), rel, "a.deb", dir); err == nil {
		t.Fatal("missing SHA256SUMS accepted")
	}
}
