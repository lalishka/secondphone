// Package googleca gets account secrets (external account binding keys) for
// Google Trust Services' ACME servers from Google Cloud's Public CA API:
// https://docs.cloud.google.com/certificate-manager/docs/public-ca-tutorial
package googleca

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/mholt/acmez/v3/acme"
)

const scope = "https://www.googleapis.com/auth/cloud-platform"

const apiEndpoint = "https://publicca.googleapis.com"

// Source signs in with a service account that has the role
// roles/publicca.externalAccountKeyCreator and nothing else.
type Source struct {
	// KeyFile is the service account's JSON key. It is read for each request
	// and never kept, so a new key needs no restart.
	KeyFile string

	// Endpoint replaces the API's address in tests.
	Endpoint string
}

type serviceAccount struct {
	ProjectID    string `json:"project_id"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
	ClientEmail  string `json:"client_email"`
	TokenURI     string `json:"token_uri"`
	key          *rsa.PrivateKey
}

// NewEAB returns a fresh account secret, good for one ACME account within 7
// days. Errors name the step and the HTTP status only: they are logged.
func (s *Source) NewEAB(ctx context.Context) (acme.EAB, error) {
	endpoint := s.Endpoint
	if endpoint == "" {
		endpoint = apiEndpoint
	}
	sa, err := s.account()
	if err != nil {
		return acme.EAB{}, err
	}
	token, err := sa.token(ctx, time.Now())
	if err != nil {
		return acme.EAB{}, err
	}
	const step = "Google account key"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		endpoint+"/v1/projects/"+url.PathEscape(sa.ProjectID)+"/locations/global/externalAccountKeys", strings.NewReader("{}"))
	if err != nil {
		return acme.EAB{}, errors.New(step + ": bad address")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	var out struct {
		KeyID     string `json:"keyId"`
		B64MacKey []byte `json:"b64MacKey"`
	}
	if err := do(req, step, &out); err != nil {
		return acme.EAB{}, err
	}
	// The field is bytes holding base64url text, which JSON encodes once more.
	mac := string(bytes.TrimRight(out.B64MacKey, "="))
	if _, err := base64.RawURLEncoding.DecodeString(mac); err != nil {
		mac = base64.RawURLEncoding.EncodeToString(out.B64MacKey)
	}
	if out.KeyID == "" || mac == "" {
		return acme.EAB{}, errors.New(step + ": unexpected answer")
	}
	return acme.EAB{KeyID: out.KeyID, MACKey: mac}, nil
}

// Check reads the key file and says what is wrong with it, if anything.
func (s *Source) Check() error {
	_, err := s.account()
	return err
}

func (s *Source) account() (*serviceAccount, error) {
	unreadable := errors.New("service account key file cannot be read")
	f, err := os.Open(s.KeyFile)
	if err != nil {
		return nil, unreadable
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, unreadable
	}
	// The group bits are left alone: systemd's LoadCredential lets the service
	// in with an ACL, and those bits then show the ACL's mask.
	if info.Mode().Perm()&0o007 != 0 {
		return nil, errors.New("service account key file is open to every user of this machine: chmod 600 it")
	}
	data, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return nil, unreadable
	}
	bad := errors.New("not a service account key file")
	var sa serviceAccount
	if json.Unmarshal(data, &sa) != nil || sa.ProjectID == "" || sa.ClientEmail == "" || sa.TokenURI == "" {
		return nil, bad
	}
	block, _ := pem.Decode([]byte(sa.PrivateKey))
	if block == nil {
		return nil, bad
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, bad
	}
	var ok bool
	if sa.key, ok = key.(*rsa.PrivateKey); !ok {
		return nil, bad
	}
	return &sa, nil
}

// token trades a signed assertion for an access token (RFC 7523):
// https://developers.google.com/identity/protocols/oauth2/service-account#httprest
func (sa *serviceAccount) token(ctx context.Context, now time.Time) (string, error) {
	const step = "Google sign-in"
	part := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signed := part(map[string]string{"alg": "RS256", "typ": "JWT", "kid": sa.PrivateKeyID}) + "." + part(map[string]any{
		"iss": sa.ClientEmail, "scope": scope, "aud": sa.TokenURI, "iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix(),
	})
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, sa.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", errors.New(step + ": cannot sign")
	}
	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {signed + "." + base64.RawURLEncoding.EncodeToString(sig)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sa.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", errors.New(step + ": bad address")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := do(req, step, &out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", errors.New(step + ": unexpected answer")
	}
	return out.AccessToken, nil
}

func do(req *http.Request, step string, out any) error {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return errors.New(step + ": no answer") // err names the project
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", step, resp.StatusCode)
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(out) != nil {
		return errors.New(step + ": unexpected answer")
	}
	return nil
}
