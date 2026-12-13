package embed

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbedTextsOrderAndShape(t *testing.T) {
	var sawInputs []string
	var sawFormat string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input          any    `json:"input"`
			EncodingFormat string `json:"encoding_format"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		sawFormat = req.EncodingFormat
		if arr, ok := req.Input.([]any); ok {
			for _, v := range arr {
				sawInputs = append(sawInputs, v.(string))
			}
		}
		// Return reversed indices to prove the client sorts by index.
		enc, _ := json.Marshal([]float32{0, 1})
		enc2, _ := json.Marshal([]float32{1, 0})
		json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"index": 1, "embedding": json.RawMessage(enc2)},
				{"index": 0, "embedding": json.RawMessage(enc)},
			},
		})
	}))
	defer srv.Close()
	c := NewClient(srv.URL, 2)
	vecs, err := c.EmbedTexts(context.Background(), []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(vecs) != 2 || vecs[0][0] != 0 || vecs[0][1] != 1 {
		t.Fatalf("vectors = %v", vecs)
	}
	if len(sawInputs) != 2 || sawInputs[0] != "a" {
		t.Fatalf("inputs = %v", sawInputs)
	}
	if sawFormat != "float" {
		t.Fatalf("format = %q", sawFormat)
	}
}

func TestEmbedImageAndAudioShapes(t *testing.T) {
	cases := []struct {
		name string
		call func(*Client) error
		want string
	}{
		{"image", func(c *Client) error {
			_, err := c.EmbedImage(context.Background(), []byte("img"), "image/png")
			return err
		}, "image_url"},
		{"audio", func(c *Client) error {
			_, err := c.EmbedAudio(context.Background(), []byte("wav"))
			return err
		}, "input_audio"},
		{"image_text", func(c *Client) error {
			_, err := c.EmbedImageText(context.Background(), "a page", []byte("img"), "image/png")
			return err
		}, "text"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var raw string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				raw = string(b)
				json.NewEncoder(w).Encode(map[string]any{
					"data": []map[string]any{{"index": 0, "embedding": []float32{1, 0}}},
				})
			}))
			defer srv.Close()
			c := NewClient(srv.URL, 2)
			if err := tc.call(c); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(raw, tc.want) {
				t.Fatalf("payload missing %q: %s", tc.want, raw)
			}
		})
	}
}

func TestDecodeBase64Embedding(t *testing.T) {
	// 0 and 1 as little-endian float32.
	b := make([]byte, 8)
	b[0] = 0
	b[4] = 0
	b[5] = 0
	b[6] = 0x80
	b[7] = 0x3f
	v, err := decodeEmbedding([]byte(`"` + base64.StdEncoding.EncodeToString(b) + `"`))
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 2 || v[1] != 1 {
		t.Fatalf("v = %v", v)
	}
}
