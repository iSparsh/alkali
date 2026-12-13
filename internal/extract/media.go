package extract

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rwcarlsen/goexif/exif"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/util"
)

// extractImage embeds the picture itself and, when Tesseract is available,
// its text as a separate chunk. That gives screenshots both visual and exact
// text recall, which neither channel has alone.
func extractImage(ctx context.Context, src Source, plan Plan, cfg *config.Config, sink Sink) error {
	b, mime, tmp, err := prepareImage(ctx, src.Path, src.Ext)
	if tmp != "" {
		defer os.Remove(tmp)
	}
	if err != nil {
		return err
	}
	if meta, taken := exifMetadata(src.Path); meta != "" {
		if err := sink(Part{Modality: ModalityText, Text: meta, ExifTimeNS: taken}); err != nil {
			return err
		}
	}
	if err := sink(Part{Modality: ModalityImage, Image: b, ImageMIME: mime}); err != nil {
		return err
	}
	wantOCR := cfg.Index.OCR && (cfg.Index.OCRImages || (cfg.Index.OCRScreenshots && isScreenshot(src.Path)))
	if !wantOCR || !util.HasBinary("tesseract") {
		return nil
	}
	ocrPath := src.Path
	if tmp != "" {
		ocrPath = tmp
	}
	text := ocrFile(ctx, ocrPath, cfg)
	if text == "" {
		return nil
	}
	budget := effectiveBudget(plan, cfg) - 1
	if budget < 1 {
		budget = 1
	}
	chunks := ChunkText(text, cfg.Chunk.TextChars, cfg.Chunk.TextOverlap)
	if len(chunks) > budget {
		chunks = chunks[:budget]
	}
	for _, c := range chunks {
		if err := sink(Part{Modality: ModalityText, Text: c}); err != nil {
			return err
		}
	}
	return nil
}

// ocrFile returns Tesseract text for path when confidence is high enough.
// Handwritten pages often produce fluent-looking garbage at low confidence;
// they keep their image vector but do not pollute the text index.
func ocrFile(ctx context.Context, path string, cfg *config.Config) string {
	if !cfg.Index.OCR || !util.HasBinary("tesseract") {
		return ""
	}
	langs := cfg.Index.OCRLanguages
	if langs == "" {
		langs = "eng"
	}
	base := filepath.Join(os.TempDir(), fmt.Sprintf("alkali-ocr-%d", time.Now().UnixNano()))
	defer os.Remove(base + ".tsv")
	var env []string
	if dir := cfg.OCRDataDir(); dir != "" {
		if _, err := os.Stat(filepath.Join(dir, "eng.traineddata")); err == nil {
			env = append(env, "TESSDATA_PREFIX="+dir)
		}
	}
	_, err := util.RunEnvLimited(ctx, 90*time.Second, env, "tesseract", path, base,
		"-l", langs, "--psm", "3", "-c", "tessedit_create_tsv=1")
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(base + ".tsv")
	if err != nil {
		return ""
	}
	text, conf, words := parseTesseractTSV(b)
	if words < 3 || conf < float64(cfg.Index.OCRMinConfidence) {
		return ""
	}
	return strings.TrimSpace(text)
}

func parseTesseractTSV(b []byte) (text string, conf float64, words int) {
	lines := strings.Split(string(b), "\n")
	var out []string
	var total float64
	lastLine := ""
	for i, line := range lines {
		if i == 0 || line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 12 || f[0] != "5" {
			continue
		}
		c, err := strconv.ParseFloat(f[10], 64)
		if err != nil || c < 0 {
			continue
		}
		word := f[11]
		if strings.TrimSpace(word) == "" {
			continue
		}
		if lastLine != "" && f[4] != lastLine {
			out = append(out, "\n")
		}
		lastLine = f[4]
		out = append(out, word)
		total += c
		words++
	}
	if words == 0 {
		return "", 0, 0
	}
	return strings.Join(out, " "), total / float64(words), words
}

func emitOCRText(src Source, cfg *config.Config, text string, page int, sink Sink) error {
	chunks := ChunkText(text, cfg.Chunk.TextChars, cfg.Chunk.TextOverlap)
	if len(chunks) > 4 {
		chunks = chunks[:4]
	}
	for _, c := range chunks {
		if err := sink(Part{Modality: ModalityText, Text: c, Page: page}); err != nil {
			return err
		}
	}
	return nil
}

// exifMetadata returns a compact searchable metadata line and capture time.
// It only reads the header; unsupported images simply return empty.
func exifMetadata(path string) (string, int64) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0
	}
	defer f.Close()
	x, err := exif.Decode(f)
	if err != nil {
		return "", 0
	}
	var parts []string
	var taken int64
	if t, err := x.DateTime(); err == nil && !t.IsZero() {
		parts = append(parts, "taken "+t.Format("2006-01-02 15:04"))
		taken = t.UnixNano()
	}
	for _, tag := range []struct {
		name string
		key  exif.FieldName
	}{{"camera make", exif.Make}, {"camera model", exif.Model}} {
		if v, err := x.Get(tag.key); err == nil {
			if s := strings.TrimSpace(v.String()); s != "" {
				parts = append(parts, tag.name+" "+s)
			}
		}
	}
	if lat, lon, err := x.LatLong(); err == nil {
		parts = append(parts, fmt.Sprintf("GPS %.6f,%.6f", lat, lon))
	}
	if len(parts) == 0 {
		return "", taken
	}
	return "Photo metadata: " + strings.Join(parts, "; "), taken
}

func isScreenshot(path string) bool {
	low := strings.ToLower(path)
	base := filepath.Base(low)
	return strings.Contains(base, "screenshot") || strings.Contains(base, "screen shot") ||
		strings.Contains(low, "/screenshots/") || strings.Contains(low, "/screenshot/")
}

// prepareImage returns JPEG/PNG bytes the model can decode, plus a temporary
// converted path when the source format needs ffmpeg.
func prepareImage(ctx context.Context, path, ext string) ([]byte, string, string, error) {
	switch ext {
	case ".jpg", ".jpeg":
		b, err := os.ReadFile(path)
		return b, "image/jpeg", "", err
	case ".png":
		b, err := os.ReadFile(path)
		return b, "image/png", "", err
	}
	if !util.HasBinary("ffmpeg") {
		return nil, "", "", fmt.Errorf("ffmpeg needed for %s images", ext)
	}
	b, err := util.RunLimited(ctx, 90*time.Second,
		"ffmpeg", "-v", "error", "-nostdin", "-y", "-i", path,
		"-frames:v", "1", "-vf", "scale='min(1400,iw)':-2",
		"-q:v", "4", "-f", "image2pipe", "-vcodec", "mjpeg", "-")
	if err != nil {
		return nil, "", "", err
	}
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("alkali-img-%d.jpg", time.Now().UnixNano()))
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return nil, "", "", err
	}
	return b, "image/jpeg", tmp, nil
}

// extractAudio decodes to 16 kHz mono PCM and emits overlapping 30 s windows.
// Audio embeddings are position-less speech/sound vectors, so the window is
// the retrieval unit and the timestamp is what a result points at.
func extractAudio(ctx context.Context, src Source, cfg *config.Config, sink Sink) error {
	if !util.HasBinary("ffmpeg") {
		return emitNameOnly(src, sink)
	}
	duration := mediaDuration(ctx, src.Path)
	maxDur := float64(cfg.Chunk.MaxAudioDurationSec)
	if maxDur <= 0 {
		maxDur = 3 * 3600
	}
	if duration <= 0 || duration > maxDur {
		duration = maxDur
	}
	return audioWindows(ctx, src.Path, duration, cfg, sink)
}

func audioWindows(ctx context.Context, path string, duration float64, cfg *config.Config, sink Sink) error {
	dir, err := os.MkdirTemp("", "alkali-audio-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	wavPath := filepath.Join(dir, "audio.wav")
	maxDur := strconv.Itoa(int(math.Ceil(duration)))
	_, err = util.RunLimited(ctx, 30*time.Minute,
		"ffmpeg", "-v", "error", "-nostdin", "-y", "-i", path,
		"-vn", "-ac", "1", "-ar", "16000", "-t", maxDur,
		"-c:a", "pcm_s16le", wavPath)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(wavPath)
	if err != nil {
		return err
	}
	pcm, sampleRate, channels, bits, err := parseWAV(b)
	if err != nil {
		return err
	}
	if len(pcm) == 0 {
		return emitNameOnly(Source{Path: path}, sink)
	}
	win := cfg.Chunk.AudioWindow
	if win <= 0 {
		win = 30
	}
	overlap := cfg.Chunk.AudioOverlap
	if overlap < 0 || overlap >= win {
		overlap = 5
	}
	step := win - overlap
	bytesPerSec := sampleRate * channels * bits / 8
	if bytesPerSec <= 0 {
		return fmt.Errorf("bad wav format")
	}
	totalSec := float64(len(pcm)) / float64(bytesPerSec)
	emitted := 0
	for start := 0.0; start < totalSec; {
		end := math.Min(start+float64(win), totalSec)
		from := int(start * float64(bytesPerSec))
		to := int(end * float64(bytesPerSec))
		from -= from % (channels * bits / 8)
		to -= to % (channels * bits / 8)
		if to > len(pcm) {
			to = len(pcm)
		}
		if to <= from {
			break
		}
		if cfg.Chunk.VAD && silentFraction(pcm[from:to], sampleRate, channels, bits, cfg.Chunk.VADThresholdDB) >= cfg.Chunk.VADSilenceRatio {
			if end >= totalSec {
				break
			}
			start += float64(step)
			continue
		}
		part := makeWAV(pcm[from:to], sampleRate, channels, bits)
		if err := sink(Part{
			Modality: ModalityAudio,
			Audio:    part,
			StartMS:  int64(start * 1000),
			EndMS:    int64(end * 1000),
		}); err != nil {
			return err
		}
		emitted++
		if end >= totalSec {
			break
		}
		start += float64(step)
	}
	if emitted == 0 {
		return emitNameOnly(Source{Path: path}, sink)
	}
	return nil
}

func mediaDuration(ctx context.Context, path string) float64 {
	if !util.HasBinary("ffprobe") {
		return 0
	}
	b, err := util.RunLimited(ctx, 20*time.Second, "ffprobe",
		"-v", "error", "-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1", path)
	if err != nil {
		return 0
	}
	f, _ := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
	return f
}

func hasAudioStream(ctx context.Context, path string) bool {
	if !util.HasBinary("ffprobe") {
		return false
	}
	b, err := util.RunLimited(ctx, 20*time.Second, "ffprobe",
		"-v", "error", "-select_streams", "a:0", "-show_entries", "stream=codec_type",
		"-of", "default=nw=1:nk=1", path)
	if err != nil {
		return false
	}
	return strings.Contains(string(b), "audio")
}

// extractVideo samples frames at a bounded rate and embeds the soundtrack in
// the same windows used for audio files. Each frame/audio part carries its
// timestamp so a hit points to a moment.
func extractVideo(ctx context.Context, src Source, cfg *config.Config, sink Sink) error {
	if !util.HasBinary("ffmpeg") {
		return emitNameOnly(src, sink)
	}
	duration := mediaDuration(ctx, src.Path)
	maxDur := float64(cfg.Chunk.MaxVideoDurationSec)
	if maxDur <= 0 {
		maxDur = 6 * 3600
	}
	if duration <= 0 || duration > maxDur {
		duration = maxDur
	}
	maxFrames := cfg.Chunk.VideoMaxFrames
	if maxFrames <= 0 {
		maxFrames = 240
	}
	minInterval := float64(cfg.Chunk.VideoMinIntervalMS) / 1000
	if minInterval <= 0 {
		minInterval = 1
	}
	interval := minInterval
	if duration > 0 {
		need := duration / float64(maxFrames)
		if need > interval {
			interval = need
		}
	}
	if err := videoFrames(ctx, src.Path, duration, interval, maxFrames, cfg, sink); err != nil {
		return err
	}
	if hasAudioStream(ctx, src.Path) {
		// Errors here are non-fatal: the visual frames are still useful.
		_ = audioWindows(ctx, src.Path, duration, cfg, sink)
	}
	return nil
}

func videoFrames(ctx context.Context, path string, duration, interval float64, maxFrames int, cfg *config.Config, sink Sink) error {
	dir, err := os.MkdirTemp("", "alkali-video-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	pattern := filepath.Join(dir, "f_%06d.jpg")

	// Try scene-change extraction first: it keeps distinct visual events and
	// drops the near-duplicate frames that dominate ordinary video.
	if cfg.Chunk.VideoScene {
		threshold := cfg.Chunk.VideoSceneThreshold
		if threshold <= 0 {
			threshold = 0.30
		}
		args := []string{
			"-v", "error", "-nostdin", "-y", "-i", path,
			"-vf", fmt.Sprintf("select='gt(scene,%.3f)',scale='min(1024,iw)':-2", threshold),
			"-fps_mode", "vfr", "-q:v", "4", "-frames:v", strconv.Itoa(maxFrames), pattern,
		}
		if duration > 0 {
			args = append([]string{"-t", strconv.Itoa(int(math.Ceil(duration)) + 1)}, args...)
		}
		if _, err := util.RunLimited(ctx, 30*time.Minute, "ffmpeg", args...); err == nil {
			if n, err := emitVideoDir(dir, duration, 0, sink); err == nil && n > 0 {
				return nil
			}
		}
		// No scene cuts (or the filter produced no packets): one representative
		// frame is enough for a static clip; do not duplicate it at 1 fps.
		one := filepath.Join(dir, "one_%06d.jpg")
		args = []string{
			"-v", "error", "-nostdin", "-y", "-i", path,
			"-vf", "scale='min(1024,iw)':-2", "-q:v", "4", "-frames:v", "1", one,
		}
		if _, err := util.RunLimited(ctx, 2*time.Minute, "ffmpeg", args...); err == nil {
			if n, err := emitVideoDir(dir, duration, 0, sink); err == nil && n > 0 {
				return nil
			}
		}
	}

	// Fallback to bounded fixed-rate sampling.
	fps := 1.0 / interval
	args := []string{
		"-v", "error", "-nostdin", "-y", "-i", path,
		"-vf", fmt.Sprintf("fps=%.8f,scale='min(1024,iw)':-2", fps),
		"-q:v", "4", "-frames:v", strconv.Itoa(maxFrames), pattern,
	}
	if duration > 0 {
		args = append([]string{"-t", strconv.Itoa(int(math.Ceil(duration)) + 1)}, args...)
	}
	if _, err := util.RunLimited(ctx, 30*time.Minute, "ffmpeg", args...); err != nil {
		return err
	}
	if n, err := emitVideoDir(dir, duration, interval, sink); err != nil || n == 0 {
		if err != nil {
			return err
		}
		return fmt.Errorf("no video frames extracted")
	}
	return nil
}

func emitVideoDir(dir string, duration, interval float64, sink Sink) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var frames []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jpg") {
			frames = append(frames, e.Name())
		}
	}
	if len(frames) == 0 {
		return 0, nil
	}
	for i, name := range frames {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		start := int64(float64(i) * interval * 1000)
		end := start + int64(interval*1000)
		if interval <= 0 && duration > 0 {
			start = int64(float64(i) / float64(len(frames)) * duration * 1000)
			end = int64(float64(i+1) / float64(len(frames)) * duration * 1000)
		}
		if err := sink(Part{
			Modality:  ModalityFrame,
			Image:     b,
			ImageMIME: "image/jpeg",
			StartMS:   start,
			EndMS:     end,
		}); err != nil {
			return i, err
		}
	}
	return len(frames), nil
}

// silentFraction estimates the share of near-silent 20ms frames. This is a
// cheap VAD replacement; it removes dead air before the audio encoder, without
// an ONNX model dependency.
func silentFraction(pcm []byte, sampleRate, channels, bits int, thresholdDB float64) float64 {
	if len(pcm) < 2 || sampleRate <= 0 || channels <= 0 || bits != 16 {
		return 0
	}
	threshold := math.Pow(10, thresholdDB/20) * 32768
	frameBytes := (sampleRate / 50) * channels * 2
	if frameBytes < 2 {
		return 0
	}
	silent, total := 0, 0
	for off := 0; off+2 <= len(pcm); off += frameBytes {
		end := off + frameBytes
		if end > len(pcm) {
			end = len(pcm)
		}
		var sum float64
		n := 0
		for i := off; i+1 < end; i += 2 {
			v := float64(int16(binary.LittleEndian.Uint16(pcm[i:])))
			sum += v * v
			n++
		}
		if n == 0 {
			continue
		}
		total++
		if math.Sqrt(sum/float64(n)) < threshold {
			silent++
		}
	}
	if total == 0 {
		return 0
	}
	return float64(silent) / float64(total)
}

func parseWAV(b []byte) (pcm []byte, sampleRate, channels, bits int, err error) {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, 0, 0, 0, fmt.Errorf("not a wav")
	}
	pos := 12
	for pos+8 <= len(b) {
		id := string(b[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(b[pos+4 : pos+8]))
		body := pos + 8
		switch id {
		case "fmt ":
			if body+16 > len(b) {
				return nil, 0, 0, 0, fmt.Errorf("truncated fmt")
			}
			channels = int(binary.LittleEndian.Uint16(b[body+2 : body+4]))
			sampleRate = int(binary.LittleEndian.Uint32(b[body+4 : body+8]))
			bits = int(binary.LittleEndian.Uint16(b[body+14 : body+16]))
		case "data":
			end := body + size
			if end > len(b) {
				end = len(b)
			}
			pcm = b[body:end]
		}
		pos = body + size
		if size%2 == 1 {
			pos++
		}
	}
	if sampleRate == 0 || channels == 0 || bits == 0 {
		return nil, 0, 0, 0, fmt.Errorf("missing fmt chunk")
	}
	return pcm, sampleRate, channels, bits, nil
}

func makeWAV(pcm []byte, sampleRate, channels, bits int) []byte {
	var b bytes.Buffer
	dataLen := len(pcm)
	byteRate := sampleRate * channels * bits / 8
	blockAlign := channels * bits / 8
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+dataLen))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, uint32(16))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint16(channels))
	binary.Write(&b, binary.LittleEndian, uint32(sampleRate))
	binary.Write(&b, binary.LittleEndian, uint32(byteRate))
	binary.Write(&b, binary.LittleEndian, uint16(blockAlign))
	binary.Write(&b, binary.LittleEndian, uint16(bits))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(dataLen))
	b.Write(pcm)
	return b.Bytes()
}
