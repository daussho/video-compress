package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

type stream struct {
	Type        string          `json:"codec_type"`
	Codec       string          `json:"codec_name"`
	Width       int             `json:"width"`
	Height      int             `json:"height"`
	Pixel       string          `json:"pix_fmt"`
	Start       string          `json:"start_time"`
	Duration    string          `json:"duration"`
	Rate        string          `json:"r_frame_rate"`
	AverageRate string          `json:"avg_frame_rate"`
	Frames      string          `json:"nb_frames"`
	BitRate     json.RawMessage `json:"bit_rate"`
}

type Media struct {
	Streams []stream `json:"streams"`
	Format  struct {
		Duration string `json:"duration"`
		Start    string `json:"start_time"`
	} `json:"format"`
}

func number(raw json.RawMessage) float64 {
	value, _ := strconv.ParseFloat(strings.Trim(string(raw), "\""), 64)
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	return value
}

func (m Media) video() stream {
	for _, s := range m.Streams {
		if s.Type == "video" {
			return s
		}
	}
	return stream{}
}

func (m Media) duration() float64 {
	d, _ := strconv.ParseFloat(m.Format.Duration, 64)
	if math.IsNaN(d) || math.IsInf(d, 0) || d < 0 {
		return 0
	}
	return d
}

func (m Media) estimate(t Tier) int64 {
	duration := m.duration()
	if duration <= 0 {
		return -1
	}
	audio := 0.0
	for _, s := range m.Streams {
		if s.Type == "audio" {
			audio = number(s.BitRate)
			if audio <= 0 {
				return -1
			}
			break
		}
	}
	size := duration * (float64(t.Kbps*1000) + audio) / 8
	if size >= math.MaxInt64 {
		return -1
	}
	return int64(math.Round(size))
}

func probe(ctx context.Context, path string) (Media, error) {
	var out, stderr bytes.Buffer
	var media Media
	err := command(ctx, "ffprobe", []string{"-v", "error", "-show_entries",
		"stream=codec_type,codec_name,width,height,pix_fmt,bit_rate,start_time,duration,r_frame_rate,avg_frame_rate,nb_frames:format=duration,start_time", "-of", "json", path},
		&out, &stderr)
	if err != nil {
		return media, fmt.Errorf("probe %s: %w: %s", path, err, strings.TrimSpace(stderr.String()))
	}
	if err := json.Unmarshal(out.Bytes(), &media); err != nil {
		return media, fmt.Errorf("invalid ffprobe response: %w", err)
	}
	if media.video().Codec == "" {
		return media, fmt.Errorf("no video stream: %s", path)
	}
	return media, nil
}

func validVideo(ctx context.Context, path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return false
	}
	_, err = probe(ctx, path)
	return err == nil
}

func outputs(path string) (string, string) {
	base := strings.TrimSuffix(path, filepath.Ext(path))
	return base + "_out.mp4", base + "_out.part.mp4"
}

type lockedWriter struct {
	mu     sync.Mutex
	writer io.Writer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writer.Write(p)
}

func (a *App) encode(ctx context.Context, args []string, duration float64) error {
	prefix := []string{"-hide_banner", "-loglevel", "error", "-stats"}
	if a.Config.Verbose {
		return command(ctx, "ffmpeg", args, a.Out, a.Err)
	}
	if duration <= 0 {
		return command(ctx, "ffmpeg", append(prefix, args...), a.Out, a.Err)
	}
	errorOutput := &lockedWriter{writer: a.Err}
	reader, writer := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(reader)
		elapsed, speed := 0.0, 0.0
		terminal := false
		if file, ok := a.Err.(*os.File); ok {
			info, err := file.Stat()
			terminal = err == nil && info.Mode()&os.ModeCharDevice != 0
		}
		shown := false
		for scanner.Scan() {
			key, value, _ := strings.Cut(scanner.Text(), "=")
			switch key {
			case "out_time_us":
				elapsed, _ = strconv.ParseFloat(value, 64)
				elapsed /= 1e6
			case "speed":
				speed, _ = strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(value, "x")), 64)
			case "progress":
				elapsed = math.Max(0, math.Min(duration, elapsed))
				if value == "end" {
					elapsed = duration
				}
				eta := "--:--:--"
				if speed > 0 {
					seconds := int((duration - elapsed) / speed)
					eta = fmt.Sprintf("%02d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
				}
				if terminal {
					fmt.Fprint(errorOutput, "\r")
				}
				fmt.Fprintf(errorOutput, "Progress: %5.1f%% | Speed: %.1fx | ETA: %s", elapsed/duration*100, speed, eta)
				if !terminal {
					fmt.Fprintln(errorOutput)
				}
				shown = true
			}
		}
		if terminal && shown {
			fmt.Fprintln(errorOutput)
		}
		_ = reader.Close()
	}()
	err := command(ctx, "ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-nostats", "-progress", "pipe:1"}, args...), writer, errorOutput)
	_ = writer.Close()
	<-done
	return err
}
