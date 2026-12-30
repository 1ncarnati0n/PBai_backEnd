package kis

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
)

type Reader struct {
	base, key, secret, cache string
	client                   *http.Client
	mu                       sync.Mutex
	last                     time.Time
	token                    cachedToken
}

type cachedToken struct {
	Value   string    `json:"access_token"`
	Expires time.Time `json:"expires"`
}

func New(key, secret, dir string) *Reader {
	r := &Reader{base: "https://openapi.koreainvestment.com:9443", key: key, secret: secret,
		cache:  filepath.Join(dir, fmt.Sprintf("kis-%x.json", sha256.Sum256([]byte(key)))),
		client: &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if data, err := os.ReadFile(r.cache); err == nil {
		var token cachedToken
		if json.Unmarshal(data, &token) == nil {
			r.token = token
		}
	}
	return r
}

// The provider limits issuance to once a minute. Serialize renewal and
// reuse the private cache across server restarts, even across multiple symbols.
func (r *Reader) access(ctx context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if r.token.Value != "" && now.Add(time.Minute).Before(r.token.Expires) {
		return r.token.Value, nil
	}
	if now.Sub(r.last) < time.Minute {
		return "", marketdata.ErrCredentials
	}
	r.last = now
	data, err := json.Marshal(map[string]string{"grant_type": "client_credentials", "appkey": r.key, "appsecret": r.secret})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.base+"/oauth2/tokenP", bytes.NewReader(data))
	if err != nil {
		return "", marketdata.ErrUpstream
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := r.client.Do(req)
	if err != nil {
		return "", marketdata.ErrUpstream
	}
	defer res.Body.Close()
	var body struct {
		Token   string `json:"access_token"`
		Expires string `json:"access_token_token_expired"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&body) != nil || body.Token == "" {
		return "", marketdata.ErrCredentials
	}
	zone, _ := domain.MarketKR.Zone()
	expires, err := time.ParseInLocation(time.DateTime, body.Expires, zone)
	if err != nil || !expires.After(now.Add(time.Minute)) {
		return "", marketdata.ErrCredentials
	}
	r.token = cachedToken{Value: body.Token, Expires: expires}
	// Cache failure must not trigger another request for a valid token.
	if f, err := os.CreateTemp(filepath.Dir(r.cache), ".kis-*"); err == nil {
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(r.token)
		if closeErr := f.Close(); err == nil && closeErr == nil {
			_ = os.Rename(f.Name(), r.cache)
		}
	}
	return body.Token, nil
}
