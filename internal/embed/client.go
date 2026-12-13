// Package embed talks to a llama.cpp embeddings server running
// EmbeddingGemma 2. Text, images and audio all return vectors in the same
// 768-dimensional space.
package embed

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sparsh/alkali/internal/vecstore"
)

// Client is an OpenAI-compatible embeddings client.
type Client struct {
	baseURL string
	http    *http.Client
	dim     int
	sem     chan struct{}
}

// NewClient returns a client for baseURL (e.g. http://127.0.0.1:18080).
func NewClient(baseURL string, dim int) *Client {
	return NewClientWithConcurrency(baseURL, dim, 1)
}

// NewClientWithConcurrency allows up to n simultaneous requests. This should
// match llama-server's --parallel slots; higher values need more VRAM.
func NewClientWithConcurrency(baseURL string, dim, n int) *Client {
	if n < 1 {
		n = 1
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http: &http.Client{
			Timeout: 10 * time.Minute,
			Transport: &http.Transport{
				MaxIdleConns:        n + 2,
				MaxIdleConnsPerHost: n + 2,
				IdleConnTimeout:     90 * time.Second,
			},
		},
		dim: dim,
		sem: make(chan struct{}, n),
	}
}

// Dim returns the expected output width.
func (c *Client) Dim() int { return c.dim }

// QueryPrefix and DocumentPrefix are the task instructions from the model
// card. Using them is worth several points of retrieval quality.
const (
	QueryPrefix     = "task: search result | query: "
	CodeQueryPrefix = "task: code retrieval | query: "
)

// DocumentText formats a corpus passage the way the model was trained:
// "title: {title} | text: {content}".
func DocumentText(title, text string) string {
	if title == "" {
		title = "none"
	}
	return "title: " + title + " | text: " + text
}

// QueryText formats a search query.
func QueryText(q string) string { return QueryPrefix + q }

// CodeQuery formats a code search query.
func CodeQuery(q string) string { return CodeQueryPrefix + q }

type request struct {
	Input          any    `json:"input"`
	EncodingFormat string `json:"encoding_format,omitempty"`
	Model          string `json:"model,omitempty"`
}

type response struct {
	Data []struct {
		Embedding json.RawMessage `json:"embedding"`
		Index     int             `json:"index"`
	} `json:"data"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error,omitempty"`
}

// EmbedTexts embeds a batch of already-formatted text inputs. The batch is
// split so a request cannot exceed the server's context/batch budget.
func (c *Client) EmbedTexts(ctx context.Context, inputs []string) ([][]float32, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	batches := batchTexts(inputs, 8, 1800)
	out := make([][][]float32, len(batches))
	errs := make([]error, len(batches))
	var wg sync.WaitGroup
	for i, batch := range batches {
		wg.Add(1)
		go func(i int, batch []string) {
			defer wg.Done()
			vecs, err := c.do(ctx, request{Input: batch, EncodingFormat: "float"})
			if err == nil && len(vecs) != len(batch) {
				err = fmt.Errorf("embed: asked for %d vectors, got %d", len(batch), len(vecs))
			}
			errs[i] = err
			out[i] = vecs
		}(i, batch)
	}
	wg.Wait()
	var result [][]float32
	for i, vecs := range out {
		if errs[i] != nil {
			return nil, errs[i]
		}
		result = append(result, vecs...)
	}
	return result, nil
}

// EmbedText embeds one text input.
func (c *Client) EmbedText(ctx context.Context, input string) ([]float32, error) {
	vecs, err := c.EmbedTexts(ctx, []string{input})
	if err != nil {
		return nil, err
	}
	if len(vecs) != 1 {
		return nil, fmt.Errorf("embed: expected one vector, got %d", len(vecs))
	}
	return vecs[0], nil
}

// EmbedImage embeds one image. mime must be image/jpeg or image/png.
func (c *Client) EmbedImage(ctx context.Context, data []byte, mime string) ([]float32, error) {
	if mime == "" {
		mime = "image/jpeg"
	}
	url := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	input := []map[string]any{{
		"content": []map[string]any{{
			"type":      "image_url",
			"image_url": map[string]any{"url": url},
		}},
	}}
	vecs, err := c.do(ctx, request{Input: input, EncodingFormat: "float"})
	if err != nil {
		return nil, err
	}
	if len(vecs) != 1 {
		return nil, fmt.Errorf("embed image: expected one vector, got %d", len(vecs))
	}
	return vecs[0], nil
}

// EmbedImageText embeds an interleaved text + image input (one vector). This
// is available for visual documents where OCR text and the page image should
// share one representation; the default index still stores them separately so
// exact-text retrieval stays independent.
func (c *Client) EmbedImageText(ctx context.Context, text string, data []byte, mime string) ([]float32, error) {
	if mime == "" {
		mime = "image/jpeg"
	}
	url := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	input := []map[string]any{{
		"content": []map[string]any{
			{"type": "text", "text": text},
			{"type": "image_url", "image_url": map[string]any{"url": url}},
		},
	}}
	vecs, err := c.do(ctx, request{Input: input, EncodingFormat: "float"})
	if err != nil {
		return nil, err
	}
	if len(vecs) != 1 {
		return nil, fmt.Errorf("embed image+text: expected one vector, got %d", len(vecs))
	}
	return vecs[0], nil
}

// EmbedAudio embeds one complete WAV buffer (16 kHz mono recommended).
func (c *Client) EmbedAudio(ctx context.Context, wav []byte) ([]float32, error) {
	input := []map[string]any{{
		"content": []map[string]any{{
			"type": "input_audio",
			"input_audio": map[string]any{
				"data":   base64.StdEncoding.EncodeToString(wav),
				"format": "wav",
			},
		}},
	}}
	vecs, err := c.do(ctx, request{Input: input, EncodingFormat: "float"})
	if err != nil {
		return nil, err
	}
	if len(vecs) != 1 {
		return nil, fmt.Errorf("embed audio: expected one vector, got %d", len(vecs))
	}
	return vecs[0], nil
}

func (c *Client) do(ctx context.Context, req request) ([][]float32, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(150*attempt*attempt) * time.Millisecond):
			}
		}
		select {
		case c.sem <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		vecs, retry, err := c.once(ctx, body)
		<-c.sem
		if err == nil {
			return vecs, nil
		}
		lastErr = err
		if !retry {
			break
		}
	}
	return nil, lastErr
}

func (c *Client) once(ctx context.Context, body []byte) ([][]float32, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, true, err
	}
	if resp.StatusCode != http.StatusOK {
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return nil, retry, fmt.Errorf("embed: HTTP %d: %s", resp.StatusCode, truncate(string(b), 500))
	}
	var r response
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, false, fmt.Errorf("embed: bad JSON: %w", err)
	}
	if r.Error != nil {
		return nil, false, fmt.Errorf("embed: %s", r.Error.Message)
	}
	if len(r.Data) == 0 {
		return nil, false, fmt.Errorf("embed: empty response")
	}
	sort.Slice(r.Data, func(i, j int) bool { return r.Data[i].Index < r.Data[j].Index })
	out := make([][]float32, len(r.Data))
	for i, d := range r.Data {
		v, err := decodeEmbedding(d.Embedding)
		if err != nil {
			return nil, false, err
		}
		if c.dim > 0 && len(v) != c.dim {
			if len(v) > c.dim {
				v = vecstore.Matryoshka(v, c.dim)
			} else {
				return nil, false, fmt.Errorf("embed: vector has %d dims, want %d", len(v), c.dim)
			}
		}
		if len(v) == 0 {
			return nil, false, fmt.Errorf("embed: zero-length vector")
		}
		vecstore.Normalize(v)
		out[i] = v
	}
	return out, false, nil
}

func decodeEmbedding(raw json.RawMessage) ([]float32, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, fmt.Errorf("embed: missing embedding")
	}
	if raw[0] == '[' {
		var v []float32
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, err
		}
		return v, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("embed: unsupported embedding encoding")
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	if len(b)%4 != 0 {
		return nil, fmt.Errorf("embed: base64 vector length %d", len(b))
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return v, nil
}

func batchTexts(inputs []string, maxItems, maxTokens int) [][]string {
	var out [][]string
	cur := make([]string, 0, maxItems)
	tokens := 0
	flush := func() {
		if len(cur) > 0 {
			out = append(out, cur)
			cur = make([]string, 0, maxItems)
			tokens = 0
		}
	}
	for _, s := range inputs {
		// Rough token estimate; llama.cpp pads to the longest sequence, so a
		// conservative budget avoids exceeding n_batch on mixed lengths.
		t := len(s)/4 + 8
		if len(cur) > 0 && (len(cur) >= maxItems || tokens+t > maxTokens) {
			flush()
		}
		cur = append(cur, s)
		tokens += t
	}
	flush()
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
