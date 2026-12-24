// Package speech implements pure-Go, zero-MyGo, zero-exec HTTP STT/TTS adapters,
// speculative mid-silence transcription, anti-CSRF secret-path local loopback proxying,
// Ollama/OpenAI model discovery with vision & remote-forward checks, and acoustic onset gating.
package speech

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
)

var (
	ErrRedirectDisallowed = errors.New("speech: HTTP redirects are disallowed")
	ErrEmptyAudio         = errors.New("speech: audio buffer is empty")
	ErrResponseTooLarge   = errors.New("speech: response payload exceeds safety limit")
)

const (
	maxSTTResponseBytes = 256 * 1024
	maxTTSResponseBytes = 16 * 1024 * 1024
	defaultHTTPTimeout  = 20 * time.Second
)

func newHardenedHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = defaultHTTPTimeout
	}
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   8 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return ErrRedirectDisallowed
		},
	}
}

// EncodePCM16WAV wraps raw mono 16-bit little-endian PCM into a valid RIFF/WAVE payload.
func EncodePCM16WAV(pcm16 []byte, sampleRate int) []byte {
	if sampleRate <= 0 {
		sampleRate = 16000
	}
	dataLen := uint32(len(pcm16))
	buf := make([]byte, 44+len(pcm16))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataLen)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16) // PCM chunk size
	binary.LittleEndian.PutUint16(buf[20:22], 1)  // PCM format
	binary.LittleEndian.PutUint16(buf[22:24], 1)  // Mono
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*2)) // Byte rate
	binary.LittleEndian.PutUint16(buf[32:34], 2)                    // Block align
	binary.LittleEndian.PutUint16(buf[34:36], 16)                   // Bits per sample
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataLen)
	copy(buf[44:], pcm16)
	return buf
}

// STTConfig configures the standalone pure-Go HTTP STT adapter.
type STTConfig struct {
	BaseURL               string
	AllowLANPlaintextHTTP bool
	Model                 string
	Language              string
	Timeout               time.Duration
	APIKeyFunc            func() ([]byte, error)
}

// STTClient sends WAV-encoded audio to an OpenAI-compatible /audio/transcriptions or local whisper-server endpoint.
type STTClient struct {
	cfg    STTConfig
	client *http.Client
}

// NewSTTClient validates BaseURL and returns a hardened HTTP STT client.
func NewSTTClient(cfg STTConfig) (*STTClient, error) {
	u, err := config.VerifyCustomHTTPEndpointWithPolicy(cfg.BaseURL, cfg.AllowLANPlaintextHTTP)
	if err != nil {
		return nil, fmt.Errorf("speech stt: %w", err)
	}
	cfg.BaseURL = strings.TrimRight(u, "/")
	if strings.TrimSpace(cfg.Model) == "" {
		cfg.Model = config.DefaultSTTModel
	}
	return &STTClient{
		cfg:    cfg,
		client: newHardenedHTTPClient(cfg.Timeout),
	}, nil
}

// Close releases idle HTTP connections.
func (c *STTClient) Close() {
	if c != nil && c.client != nil {
		c.client.CloseIdleConnections()
	}
}

// Transcribe converts 16kHz mono PCM16 into text without logging or retaining API keys.
func (c *STTClient) Transcribe(ctx context.Context, pcm16 []byte, sampleRate int) (string, error) {
	if len(pcm16) == 0 {
		return "", ErrEmptyAudio
	}
	wav := EncodePCM16WAV(pcm16, sampleRate)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "audio.wav")
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(wav); err != nil {
		return "", err
	}
	_ = mw.WriteField("model", c.cfg.Model)
	if lang := strings.TrimSpace(c.cfg.Language); lang != "" && lang != "system" {
		_ = mw.WriteField("language", lang)
	}
	_ = mw.WriteField("response_format", "json")
	if err := mw.Close(); err != nil {
		return "", err
	}

	endpoint := c.cfg.BaseURL
	if !strings.HasSuffix(endpoint, "/audio/transcriptions") && !strings.HasSuffix(endpoint, "/inference") {
		endpoint += "/audio/transcriptions"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if c.cfg.APIKeyFunc != nil {
		key, kerr := c.cfg.APIKeyFunc()
		if kerr != nil {
			if !(config.IsSecretMissing(kerr) || errors.Is(kerr, config.ErrSecretStoreUnsupported)) || !config.IsKeylessLocalEndpoint(c.cfg.BaseURL, c.cfg.AllowLANPlaintextHTTP) {
				return "", fmt.Errorf("speech stt: credential error: %w", kerr)
			}
		} else if len(bytes.TrimSpace(key)) > 0 {
			defer config.ZeroBytes(key)
			req.Header.Set("Authorization", "Bearer "+string(bytes.TrimSpace(key)))
		}
	} else if !config.IsKeylessLocalEndpoint(c.cfg.BaseURL, c.cfg.AllowLANPlaintextHTTP) {
		return "", config.ErrSecretNotFound
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxSTTResponseBytes+1))
	if err != nil {
		return "", err
	}
	if len(raw) > maxSTTResponseBytes {
		return "", ErrResponseTooLarge
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("speech stt: upstream returned HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("speech stt: invalid JSON response")
	}
	return strings.TrimSpace(parsed.Text), nil
}

// Transcriber abstracts STTClient for deterministic speculative pre-start testing.
type Transcriber interface {
	Transcribe(ctx context.Context, pcm16 []byte, sampleRate int) (string, error)
}

type specAttempt struct {
	done chan struct{}
	text string
	err  error
}

// SpeculativeSTT implements mid-silence speculative transcription (inspired by opensky 120ms pre-start):
//   - Prestart() launches a cancellable transcription snapshot once silence crosses PrestartMS (e.g. 120ms).
//   - Abort() immediately cancels the speculative request if the user resumes speaking.
//   - Commit() reuses the speculative result when the audio length matches, or runs a fresh call otherwise.
type SpeculativeSTT struct {
	tr         Transcriber
	sampleRate int

	mu         sync.Mutex
	inFlight   bool
	snapBytes  int
	snapSum    [sha256.Size]byte
	cancel     context.CancelFunc
	attempt    *specAttempt
	reusedCnt  int
	abortedCnt int
}

// NewSpeculativeSTT creates a speculative pre-start wrapper over tr.
func NewSpeculativeSTT(tr Transcriber, sampleRate int) *SpeculativeSTT {
	if sampleRate <= 0 {
		sampleRate = 16000
	}
	return &SpeculativeSTT{tr: tr, sampleRate: sampleRate}
}

// Prestart begins a speculative transcription of pcmSnapshot if none is running for this exact snapshot.
func (s *SpeculativeSTT) Prestart(parent context.Context, pcmSnapshot []byte) {
	if s == nil || s.tr == nil || len(pcmSnapshot) == 0 {
		return
	}
	if parent == nil {
		parent = context.Background()
	}
	if parent.Err() != nil {
		return
	}
	cp := bytes.Clone(pcmSnapshot)
	sum := sha256.Sum256(cp)
	s.mu.Lock()
	if s.inFlight && s.snapBytes == len(cp) && s.snapSum == sum {
		s.mu.Unlock()
		return
	}
	if s.cancel != nil {
		s.cancel()
		s.abortedCnt++
	}
	ctx, cancel := context.WithCancel(parent)
	att := &specAttempt{done: make(chan struct{})}
	s.inFlight = true
	s.snapBytes = len(cp)
	s.snapSum = sum
	s.cancel = cancel
	s.attempt = att
	s.mu.Unlock()

	go func() {
		defer close(att.done)
		att.text, att.err = s.tr.Transcribe(ctx, cp, s.sampleRate)
	}()
}

// Abort cancels any in-flight speculative transcription because the user resumed speaking.
func (s *SpeculativeSTT) Abort() {
	if s == nil {
		return
	}
	s.mu.Lock()
	cancel := s.cancel
	if cancel != nil {
		s.abortedCnt++
	}
	s.inFlight = false
	s.snapBytes = 0
	s.snapSum = [sha256.Size]byte{}
	s.cancel = nil
	s.attempt = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Commit returns the final transcript, reusing an existing speculative call only when the final audio
// preserves the exact speculative PCM prefix and did not grow beyond trailing silence (<= 450ms).
func (s *SpeculativeSTT) Commit(ctx context.Context, finalPCM []byte) (string, error) {
	if s == nil || s.tr == nil {
		return "", errors.New("speech: transcriber unavailable")
	}
	maxTrailingSilenceBytes := (s.sampleRate * 2 * 450) / 1000
	s.mu.Lock()
	att := s.attempt
	snapBytes := s.snapBytes
	snapSum := s.snapSum
	lengthOK := s.inFlight && att != nil && snapBytes > 0 && len(finalPCM) >= snapBytes && (len(finalPCM)-snapBytes) <= maxTrailingSilenceBytes
	cancel := s.cancel
	s.inFlight = false
	s.snapBytes = 0
	s.snapSum = [sha256.Size]byte{}
	s.cancel = nil
	s.attempt = nil
	s.mu.Unlock()

	canReuse := lengthOK && sha256.Sum256(finalPCM[:snapBytes]) == snapSum
	if canReuse {
		s.mu.Lock()
		s.reusedCnt++
		s.mu.Unlock()
		defer func() {
			if cancel != nil {
				cancel()
			}
		}()
		select {
		case <-att.done:
			if att.err == nil {
				return att.text, nil
			}
		case <-ctx.Done():
			return "", ctx.Err()
		}
	} else if cancel != nil {
		s.mu.Lock()
		s.abortedCnt++
		s.mu.Unlock()
		cancel()
	}
	return s.tr.Transcribe(ctx, finalPCM, s.sampleRate)
}

// Stats returns counts of reused and aborted speculative transcriptions for telemetry/tests.
func (s *SpeculativeSTT) Stats() (reused, aborted int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reusedCnt, s.abortedCnt
}

// TTSConfig configures the standalone pure-Go HTTP TTS adapter (OpenAI /audio/speech or local Kokoro/Piper HTTP).
type TTSConfig struct {
	BaseURL               string
	AllowLANPlaintextHTTP bool
	Model                 string
	Voice                 string
	Speed                 float64
	Timeout               time.Duration
	APIKeyFunc            func() ([]byte, error)
}

// TTSClient synthesizes short spoken replies as 24kHz PCM16LE bytes for PlaybackClock.
type TTSClient struct {
	cfg    TTSConfig
	client *http.Client
}

// NewTTSClient validates BaseURL and returns a hardened HTTP TTS client.
func NewTTSClient(cfg TTSConfig) (*TTSClient, error) {
	u, err := config.VerifyCustomHTTPEndpointWithPolicy(cfg.BaseURL, cfg.AllowLANPlaintextHTTP)
	if err != nil {
		return nil, fmt.Errorf("speech tts: %w", err)
	}
	cfg.BaseURL = strings.TrimRight(u, "/")
	if strings.TrimSpace(cfg.Model) == "" {
		cfg.Model = config.DefaultTTSModel
	}
	if strings.TrimSpace(cfg.Voice) == "" {
		cfg.Voice = config.DefaultTTSVoice
	}
	if cfg.Speed <= 0 {
		cfg.Speed = 1.0
	}
	return &TTSClient{
		cfg:    cfg,
		client: newHardenedHTTPClient(cfg.Timeout),
	}, nil
}

// Close releases idle HTTP connections.
func (c *TTSClient) Close() {
	if c != nil && c.client != nil {
		c.client.CloseIdleConnections()
	}
}

// ResamplePCM16Mono converts raw mono 16-bit little-endian PCM from srcRate to dstRate in pure Go.
// For exact 2:1 downsampling (e.g., MOSS TTS 48000Hz -> PlaybackClock 24000Hz), it uses a 2-sample
// boxcar average to suppress high-frequency aliasing while preserving exact 2:1 duration.
func ResamplePCM16Mono(pcm []byte, srcRate, dstRate int) []byte {
	nBytes := len(pcm) &^ 1
	if nBytes == 0 || srcRate <= 0 || dstRate <= 0 || srcRate == dstRate {
		return pcm[:nBytes]
	}
	inSamples := nBytes / 2
	if srcRate == dstRate*2 {
		outSamples := inSamples / 2
		if outSamples == 0 {
			return nil
		}
		out := make([]byte, outSamples*2)
		for i := 0; i < outSamples; i++ {
			s0 := int32(int16(binary.LittleEndian.Uint16(pcm[i*4 : i*4+2])))
			s1 := int32(int16(binary.LittleEndian.Uint16(pcm[i*4+2 : i*4+4])))
			avg := int16((s0 + s1) / 2)
			binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(avg))
		}
		return out
	}
	outSamples := int((int64(inSamples) * int64(dstRate)) / int64(srcRate))
	if outSamples <= 0 {
		return nil
	}
	out := make([]byte, outSamples*2)
	ratio := float64(srcRate) / float64(dstRate)
	for i := 0; i < outSamples; i++ {
		srcPos := float64(i) * ratio
		idx0 := int(srcPos)
		if idx0 >= inSamples-1 {
			idx0 = inSamples - 1
			s := binary.LittleEndian.Uint16(pcm[idx0*2 : idx0*2+2])
			binary.LittleEndian.PutUint16(out[i*2:i*2+2], s)
			continue
		}
		frac := srcPos - float64(idx0)
		s0 := float64(int16(binary.LittleEndian.Uint16(pcm[idx0*2 : idx0*2+2])))
		s1 := float64(int16(binary.LittleEndian.Uint16(pcm[(idx0+1)*2 : (idx0+1)*2+2])))
		v := s0 + (s1-s0)*frac
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(int16(v)))
	}
	return out
}

func isMOSSTTSRequest(baseURL, model string) bool {
	if config.IsMOSSEndpoint(baseURL) {
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "moss-tts")
}

// extractWAVPCM16Mono parses a standard RIFF/WAVE buffer by walking its chunks from offset 12,
// locating both "fmt " and "data" chunks regardless of extended headers or metadata chunks.
// Supports PCM (format=1) 16-bit mono or stereo (downmixing stereo L+R to mono).
func extractWAVPCM16Mono(raw []byte) (pcm []byte, sampleRate int, ok bool) {
	if len(raw) < 12 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		return nil, 0, false
	}
	var (
		hasFmt        bool
		audioFormat   uint16
		channels      uint16
		bitsPerSample uint16
		rate          uint32
		dataSlice     []byte
	)
	off := 12
	for off+8 <= len(raw) {
		chunkID := string(raw[off : off+4])
		chunkSize := int(binary.LittleEndian.Uint32(raw[off+4 : off+8]))
		off += 8
		if chunkSize < 0 || off+chunkSize > len(raw) {
			if chunkID == "data" && off < len(raw) {
				// Tolerate streaming WAV where data size is 0xFFFFFFFF / truncated to EOF.
				dataSlice = raw[off:]
			}
			break
		}
		body := raw[off : off+chunkSize]
		switch chunkID {
		case "fmt ":
			if len(body) >= 16 {
				audioFormat = binary.LittleEndian.Uint16(body[0:2])
				channels = binary.LittleEndian.Uint16(body[2:4])
				rate = binary.LittleEndian.Uint32(body[4:8])
				bitsPerSample = binary.LittleEndian.Uint16(body[14:16])
				hasFmt = true
			}
		case "data":
			dataSlice = body
		}
		off += chunkSize
		if chunkSize%2 == 1 && off < len(raw) {
			off++ // RIFF chunks are word-aligned
		}
		if hasFmt && dataSlice != nil {
			break
		}
	}
	if !hasFmt || len(dataSlice) == 0 || audioFormat != 1 || bitsPerSample != 16 || (channels != 1 && channels != 2) {
		return nil, 0, false
	}
	if rate < 8000 || rate > 192000 {
		return nil, 0, false
	}
	if channels == 1 {
		return dataSlice[:len(dataSlice)&^1], int(rate), true
	}
	// Downmix interleaved 16-bit stereo (L, R) to mono.
	frames := len(dataSlice) / 4
	mono := make([]byte, frames*2)
	for i := 0; i < frames; i++ {
		l := int32(int16(binary.LittleEndian.Uint16(dataSlice[i*4 : i*4+2])))
		r := int32(int16(binary.LittleEndian.Uint16(dataSlice[i*4+2 : i*4+4])))
		binary.LittleEndian.PutUint16(mono[i*2:i*2+2], uint16(int16((l+r)/2)))
	}
	return mono, int(rate), true
}

// SynthesizePCM24k requests raw 24kHz PCM16 audio (stripping a WAV header and resampling
// non-24kHz streams such as MOSS TTS's 48000Hz PCM automatically).
func (c *TTSClient) SynthesizePCM24k(ctx context.Context, text string) ([]byte, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, nil
	}
	var reqBody map[string]any
	if isMOSSTTSRequest(c.cfg.BaseURL, c.cfg.Model) {
		reqBody = map[string]any{
			"model":           c.cfg.Model,
			"voice_id":        config.ResolveMOSSTTSVoiceID(c.cfg.Voice),
			"input":           trimmed,
			"response_format": "pcm",
		}
	} else {
		reqBody = map[string]any{
			"model":           c.cfg.Model,
			"voice":           c.cfg.Voice,
			"input":           trimmed,
			"speed":           c.cfg.Speed,
			"response_format": "pcm",
		}
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	endpoint := c.cfg.BaseURL
	if !strings.HasSuffix(endpoint, "/audio/speech") {
		endpoint += "/audio/speech"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.APIKeyFunc != nil {
		key, kerr := c.cfg.APIKeyFunc()
		if kerr != nil {
			if !(config.IsSecretMissing(kerr) || errors.Is(kerr, config.ErrSecretStoreUnsupported)) || !config.IsKeylessLocalEndpoint(c.cfg.BaseURL, c.cfg.AllowLANPlaintextHTTP) {
				return nil, fmt.Errorf("speech tts: credential error: %w", kerr)
			}
		} else if len(bytes.TrimSpace(key)) > 0 {
			defer config.ZeroBytes(key)
			req.Header.Set("Authorization", "Bearer "+string(bytes.TrimSpace(key)))
		}
	} else if !config.IsKeylessLocalEndpoint(c.cfg.BaseURL, c.cfg.AllowLANPlaintextHTTP) {
		return nil, config.ErrSecretNotFound
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxTTSResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxTTSResponseBytes {
		return nil, ErrResponseTooLarge
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("speech tts: upstream returned HTTP %d", resp.StatusCode)
	}
	srcRate := 24000
	if isMOSSTTSRequest(c.cfg.BaseURL, c.cfg.Model) {
		srcRate = 48000
	}
	if hdrRate := strings.TrimSpace(resp.Header.Get("X-Audio-Sample-Rate")); hdrRate != "" {
		if parsed, perr := strconv.Atoi(hdrRate); perr == nil && parsed >= 8000 && parsed <= 192000 {
			srcRate = parsed
		}
	}
	// If a server ignores response_format=pcm and returns RIFF/WAVE, parse RIFF chunks safely.
	pcm := raw
	if len(raw) >= 12 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WAVE" {
		if wavPCM, wavRate, ok := extractWAVPCM16Mono(raw); ok {
			pcm = wavPCM
			srcRate = wavRate
		} else {
			return nil, errors.New("speech tts: unsupported WAV format (expected PCM16 mono/stereo)")
		}
	}
	if srcRate != 24000 {
		return ResamplePCM16Mono(pcm, srcRate, 24000), nil
	}
	return pcm, nil
}
