package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Independent seeks preserve the frame timeline for zero-based, whole-number CFR input.
func (a *App) encodeMultiGPU(ctx context.Context, r Result, output string) error {
	if a.OS != "linux" || a.Encoder != "h264_vaapi" {
		return fmt.Errorf("requires Linux H.264 VA-API")
	}
	video := r.Media.video()
	rateText, unit, _ := strings.Cut(video.Rate, "/")
	rate, _ := strconv.Atoi(rateText)
	frames, _ := strconv.Atoi(video.Frames)
	duration, _ := strconv.ParseFloat(video.Duration, 64)
	seconds := int64(a.Config.SegmentDuration.Seconds())
	if rate <= 0 || rate > 30 || unit != "1" || video.Rate != video.AverageRate ||
		frames <= 0 || video.Start != "0.000000" || r.Media.Format.Start != "0.000000" ||
		math.IsNaN(duration) || math.Abs(duration-float64(frames)/float64(rate)) > 0.000001 {
		return fmt.Errorf("video needs a known, zero-based constant frame rate of 30 fps or less")
	}
	if duration <= float64(seconds) {
		return fmt.Errorf("video fits in one segment")
	}
	framesPerPart := int(seconds) * rate
	parts := 1 + (frames-1)/framesPerPart

	var gpus []string
	var nodes []os.FileInfo
	for _, path := range devices() {
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		info, err := f.Stat()
		f.Close()
		if err != nil {
			continue
		}
		duplicate := false
		for _, node := range nodes {
			duplicate = duplicate || os.SameFile(info, node)
		}
		if !duplicate {
			gpus, nodes = append(gpus, path), append(nodes, info)
		}
	}
	if len(gpus) < 2 {
		return fmt.Errorf("requires at least two accessible VA-API devices")
	}

	dir, err := os.MkdirTemp(filepath.Dir(output), ".vcompress-segments-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	fmt.Fprintf(a.Out, "Multi-GPU: %d devices, %d segments of up to %ds\n", min(len(gpus), parts), parts, seconds)
	workCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var workers sync.WaitGroup
	var next atomic.Int64
	for _, device := range gpus[:min(len(gpus), parts)] {
		workers.Go(func() {
			worker := App{Config: a.Config, Encoder: "h264_vaapi", Device: device}
			attempt := worker.attempts(r.Media)[0]
			for workCtx.Err() == nil {
				index := int(next.Add(1) - 1)
				if index >= parts {
					return
				}
				start := index * framesPerPart
				count := min(framesPerPart, frames-start)
				path := filepath.Join(dir, fmt.Sprintf("%d.mp4", index))
				args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
				args = append(args, attempt.Input...)
				args = append(args, "-ss", strconv.FormatInt(int64(index)*seconds, 10), "-i", r.Path,
					"-map", "0:v:0", "-an", "-frames:v", strconv.Itoa(count), "-c:v", attempt.Encoder,
					"-profile:v", "high", "-b:v", fmt.Sprintf("%dk", a.Config.Tier.Kbps), "-video_track_timescale", "90000")
				if attempt.Filter != "" {
					args = append(args, "-vf", attempt.Filter)
				}
				if err := multiGPUCommand(workCtx, append(args, path)); err != nil {
					cancel(fmt.Errorf("segment %d on %s: %w", index+1, device, err))
				}
			}
		})
	}
	workers.Wait()
	if err := context.Cause(workCtx); err != nil {
		return err
	}
	var manifest strings.Builder
	manifest.WriteString("ffconcat version 1.0\n")
	for index := range parts {
		fmt.Fprintf(&manifest, "file %d.mp4\n", index)
	}
	list := filepath.Join(dir, "segments.ffconcat")
	if err := os.WriteFile(list, []byte(manifest.String()), 0600); err != nil {
		return err
	}
	// avc3 permits the encoders' parameter sets to change at segment boundaries.
	if err := multiGPUCommand(ctx, []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-f", "concat",
		"-i", list, "-i", r.Path, "-map", "0:v:0", "-map", "1:a:0?", "-c", "copy", "-tag:v", "avc3", output}); err != nil {
		return err
	}
	merged, err := probe(ctx, output)
	if err != nil {
		return err
	}
	mergedVideo := merged.video()
	mergedDuration, err := strconv.ParseFloat(mergedVideo.Duration, 64)
	if err != nil || math.IsNaN(mergedDuration) || math.Abs(mergedDuration-duration) > 0.001 || mergedVideo.Frames != video.Frames {
		return fmt.Errorf("merged output does not match the source video timeline")
	}
	return multiGPUCommand(ctx, []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-xerror",
		"-hwaccel", "none", "-i", output, "-map", "0:v:0", "-f", "null", "-"})
}

func multiGPUCommand(ctx context.Context, args []string) error {
	var stderr bytes.Buffer
	if err := command(ctx, "ffmpeg", args, io.Discard, &stderr); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
