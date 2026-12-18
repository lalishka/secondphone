package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const maxMediaBytes = 32 << 20
const maxInlineImage = 4 << 20

type mediaStore struct {
	dir, base string
	key       []byte
}

var mediaExtensions = map[string]string{"video/mp4": ".mp4", "image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif"}
var fileName = regexp.MustCompile(`^[a-f0-9]{64}\.(mp4|png|jpg|webp|gif)$`)

func mediaName(data []byte) string {
	sum := sha256.Sum256(data)
	ext := mediaExtensions[http.DetectContentType(data)]
	if ext == "" {
		return ""
	}
	return hex.EncodeToString(sum[:]) + ext
}

// Bind the capability to this file's content, expiry and device. No directory
// or arbitrary path is ever available over HTTP.
func (m *mediaStore) sign(name, expiry string) string {
	mac := hmac.New(sha256.New, m.key)
	mac.Write([]byte(name + "/" + expiry))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (m *mediaStore) save(data []byte, now time.Time) (string, error) {
	name := mediaName(data)
	if name == "" || len(data) > maxMediaBytes {
		return "", errors.New("unsupported media")
	}
	if err := writePrivate(filepath.Join(m.dir, name), data); err != nil {
		return "", err
	}
	expiry := strconv.FormatInt(now.Add(24*time.Hour).Unix(), 10)
	return m.base + "/media/" + expiry + "/" + m.sign(name, expiry) + "/" + name, nil
}

func (m *mediaStore) load(path string, now time.Time, limit int64) ([]byte, string) {
	parts := strings.Split(path, "/")
	if len(parts) != 5 || parts[0] != "" || parts[1] != "media" || !fileName.MatchString(parts[4]) {
		return nil, ""
	}
	expiry, sig, name := parts[2], parts[3], parts[4]
	until, err := strconv.ParseInt(expiry, 10, 64)
	if err != nil || now.Unix() >= until || !hmac.Equal([]byte(m.sign(name, expiry)), []byte(sig)) {
		return nil, ""
	}
	p := filepath.Join(m.dir, name)
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, ""
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit || mediaName(data) != name {
		return nil, ""
	}
	return data, name
}

func (m *mediaStore) serve(w http.ResponseWriter, r *http.Request, now time.Time) {
	if r.Method != "GET" && r.Method != "HEAD" {
		w.WriteHeader(405)
		return
	}
	data, name := m.load(r.URL.Path, now, maxMediaBytes)
	if data == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; media-src 'self'; img-src 'self'")
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

func (m *mediaStore) images(text string, now time.Time) []any {
	var images []any
	left := int64(maxInlineImage)
	for line := range strings.Lines(text) {
		if !strings.HasPrefix(line, m.base+"/media/") {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(line))
		if err != nil || strings.HasSuffix(u.Path, ".mp4") {
			continue
		}
		data, _ := m.load(u.Path, now, left)
		if data == nil {
			continue
		}
		images = append(images, map[string]any{"type": "image", "mimeType": http.DetectContentType(data), "data": base64.StdEncoding.EncodeToString(data)})
		left -= int64(len(data))
	}
	return images
}
