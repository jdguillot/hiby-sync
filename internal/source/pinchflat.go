package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// PinchflatMaxItems is the largest page Pinchflat-NGX's /api/media returns.
// The endpoint has no offset parameter, so a source with more downloaded
// items than this cannot be listed completely.
const PinchflatMaxItems = 500

// Pinchflat reads songs straight from a Pinchflat-NGX server:
//
//	GET /api/sources                   (Basic Auth, JSON)  -> pick a source
//	GET /api/media?source_id=N&limit=  (Basic Auth, JSON)  -> list media items
//	GET /media/<uuid>/stream           (Basic Auth unless feeds are exposed)
//
// Pinchflat-NGX's management API only accepts HTTP Basic Auth (the
// BASIC_AUTH_USERNAME / BASIC_AUTH_PASSWORD settings); OIDC sessions are not
// accepted. If neither Basic Auth nor OIDC is configured the API is open.
type Pinchflat struct {
	BaseURL  string
	Username string
	Password string
	SourceID int

	// HTTP is used for all requests. Listing calls get their own timeout;
	// downloads rely on the context so large files are not cut off.
	HTTP *http.Client
}

// NewPinchflat returns a Pinchflat source.
func NewPinchflat(baseURL, user, pass string, sourceID int) *Pinchflat {
	return &Pinchflat{
		BaseURL:  strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Username: user,
		Password: pass,
		SourceID: sourceID,
		HTTP:     &http.Client{},
	}
}

func (p *Pinchflat) Describe() string {
	return fmt.Sprintf("%s (source #%d)", p.BaseURL, p.SourceID)
}

// PinchflatSource is a Pinchflat "source" (a channel or playlist).
type PinchflatSource struct {
	ID   int    `json:"id"`
	UUID string `json:"uuid"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

type apiSource struct {
	ID             int    `json:"id"`
	UUID           string `json:"uuid"`
	CustomName     string `json:"custom_name"`
	CollectionName string `json:"collection_name"`
	OriginalURL    string `json:"original_url"`
}

type apiMedia struct {
	UUID                string   `json:"uuid"`
	Title               string   `json:"title"`
	MediaFilepath       *string  `json:"media_filepath"`
	MediaSizeBytes      *int64   `json:"media_size_bytes"`
	MediaDownloadedAt   flexTime `json:"media_downloaded_at"`
	MediaRedownloadedAt flexTime `json:"media_redownloaded_at"`
	CulledAt            flexTime `json:"culled_at"`
	InsertedAt          flexTime `json:"inserted_at"`
}

// flexTime accepts RFC 3339, naive ISO 8601 (assumed UTC) and null. An
// unparseable value is treated as unknown instead of failing the listing.
type flexTime struct{ t *time.Time }

func (f *flexTime) UnmarshalJSON(b []byte) error {
	var s *string
	if err := json.Unmarshal(b, &s); err != nil || s == nil || *s == "" {
		f.t = nil
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, *s); err == nil {
			t = t.UTC()
			f.t = &t
			return nil
		}
	}
	f.t = nil
	return nil
}

func (f flexTime) set() bool { return f.t != nil }

// HTTPError is returned for non-2xx responses.
type HTTPError struct {
	Status int
	URL    string
	Body   string
}

func (e *HTTPError) Error() string {
	switch e.Status {
	case http.StatusUnauthorized:
		return "Pinchflat rejected the username/password (HTTP 401). The API needs Pinchflat's Basic Auth credentials."
	case http.StatusNotFound:
		return fmt.Sprintf("not found on Pinchflat server (HTTP 404): %s", e.URL)
	}
	msg := fmt.Sprintf("Pinchflat returned HTTP %d for %s", e.Status, e.URL)
	if e.Body != "" {
		msg += ": " + e.Body
	}
	return msg
}

func (p *Pinchflat) endpoint(elem string, query url.Values) (string, error) {
	if p.BaseURL == "" {
		return "", fmt.Errorf("%w: no Pinchflat URL configured", ErrSourceUnavailable)
	}
	u, err := url.Parse(p.BaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid Pinchflat URL %q", p.BaseURL)
	}
	u = u.JoinPath(elem)
	if query != nil {
		u.RawQuery = query.Encode()
	}
	return u.String(), nil
}

func (p *Pinchflat) do(ctx context.Context, rawURL, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if p.Username != "" || p.Password != "" {
		req.SetBasicAuth(p.Username, p.Password)
	}
	client := p.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %v", ErrSourceUnavailable, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		return nil, &HTTPError{Status: resp.StatusCode, URL: rawURL, Body: strings.TrimSpace(string(body))}
	}
	return resp, nil
}

func (p *Pinchflat) getJSON(ctx context.Context, rawURL string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	resp, err := p.do(ctx, rawURL, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf("unexpected response from %s (is this a Pinchflat-NGX server?): %w", rawURL, err)
	}
	return nil
}

// ListSources returns the server's sources so the user can pick one.
func (p *Pinchflat) ListSources(ctx context.Context) ([]PinchflatSource, error) {
	u, err := p.endpoint("api/sources", nil)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data []apiSource `json:"data"`
	}
	if err := p.getJSON(ctx, u, &payload); err != nil {
		return nil, err
	}
	out := make([]PinchflatSource, 0, len(payload.Data))
	for _, s := range payload.Data {
		name := s.CustomName
		if name == "" {
			name = s.CollectionName
		}
		if name == "" {
			name = "Source " + strconv.Itoa(s.ID)
		}
		out = append(out, PinchflatSource{ID: s.ID, UUID: s.UUID, Name: name, URL: s.OriginalURL})
	}
	return out, nil
}

func (p *Pinchflat) List(ctx context.Context) ([]Track, bool, error) {
	if p.SourceID <= 0 {
		return nil, false, errors.New("no Pinchflat source selected (open Settings and pick the playlist)")
	}
	q := url.Values{}
	q.Set("source_id", strconv.Itoa(p.SourceID))
	q.Set("limit", strconv.Itoa(PinchflatMaxItems))
	u, err := p.endpoint("api/media", q)
	if err != nil {
		return nil, false, err
	}
	var payload struct {
		Data []apiMedia `json:"data"`
	}
	if err := p.getJSON(ctx, u, &payload); err != nil {
		return nil, false, err
	}
	truncated := len(payload.Data) >= PinchflatMaxItems

	tracks := make([]Track, 0, len(payload.Data))
	for _, m := range payload.Data {
		if m.UUID == "" || m.MediaFilepath == nil || *m.MediaFilepath == "" || m.CulledAt.set() {
			continue // not downloaded (yet), or deleted by retention
		}
		// The server path may be POSIX or Windows style; only keep the name.
		name := path.Base(strings.ReplaceAll(*m.MediaFilepath, `\`, "/"))
		if name == "." || name == "/" {
			continue
		}
		t := Track{
			Key:     "pinchflat:" + m.UUID,
			RelPath: name,
			Title:   m.Title,
			Size:    -1,
		}
		if t.Title == "" {
			t.Title = titleFromName(name)
		}
		if m.MediaSizeBytes != nil && *m.MediaSizeBytes > 0 {
			t.Size = *m.MediaSizeBytes
		}
		switch {
		case m.MediaRedownloadedAt.set():
			t.ModTime = *m.MediaRedownloadedAt.t
		case m.MediaDownloadedAt.set():
			t.ModTime = *m.MediaDownloadedAt.t
		}
		switch {
		case m.MediaDownloadedAt.set():
			t.AddedAt = *m.MediaDownloadedAt.t
		case m.InsertedAt.set():
			t.AddedAt = *m.InsertedAt.t
		}
		tracks = append(tracks, t)
	}
	return tracks, truncated, nil
}

func (p *Pinchflat) Open(ctx context.Context, t Track) (io.ReadCloser, error) {
	uuid, ok := strings.CutPrefix(t.Key, "pinchflat:")
	if !ok || uuid == "" || strings.ContainsAny(uuid, "/?#") {
		return nil, fmt.Errorf("not a Pinchflat track: %q", t.Key)
	}
	u, err := p.endpoint("media/"+uuid+"/stream", nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.do(ctx, u, "")
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}
