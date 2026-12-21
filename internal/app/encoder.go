package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func devices() []string {
	if device := os.Getenv("VCOMPRESS_VAAPI_DEVICE"); device != "" {
		return []string{device}
	}
	list, _ := filepath.Glob("/dev/dri/renderD*")
	return list
}

func (a *App) selectEncoder(ctx context.Context) error {
	a.Encoder = "libx264"
	var listing bytes.Buffer
	if err := command(ctx, "ffmpeg", []string{"-encoders"}, &listing, io.Discard); err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return context.Canceled
		}
		return nil
	}
	if a.OS == "darwin" && strings.Contains(listing.String(), "h264_videotoolbox") {
		a.Encoder = "h264_videotoolbox"
		return nil
	}
	if a.OS != "linux" || !strings.Contains(listing.String(), "h264_vaapi") {
		return nil
	}
	for _, device := range devices() {
		file, err := os.OpenFile(device, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		file.Close()
		if a.Config.DryRun {
			// Preserve the selected device in the settings key for legacy cache hits.
			a.Encoder, a.Device = "h264_vaapi", device
			return nil
		}
		args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-vaapi_device", device,
			"-f", "lavfi", "-i", "color=size=640x480:rate=30", "-vf",
			"format=nv12,hwupload,scale_vaapi=w=320:h=240:format=nv12", "-frames:v", "1",
			"-c:v", "h264_vaapi", "-b:v", fmt.Sprintf("%dk", a.Config.Tier.Kbps), "-f", "null", "-"}
		if err := command(ctx, "ffmpeg", args, io.Discard, io.Discard); err == nil {
			a.Encoder, a.Device = "h264_vaapi", device
			return nil
		} else if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return context.Canceled
		}
	}
	return nil
}

type encodeAttempt struct {
	Message string
	Input   []string
	Filter  string
	Encoder string
}

func (a *App) attempts(media Media) []encodeAttempt {
	tier, video := a.Config.Tier, media.video()
	cpuFilter := ""
	if video.Height > tier.Height {
		cpuFilter = fmt.Sprintf("scale=-2:%d", tier.Height)
	}
	switch a.Encoder {
	case "h264_videotoolbox":
		gpuFilter := ""
		if video.Height > tier.Height {
			gpuFilter = fmt.Sprintf("scale_vt=-2:%d", tier.Height)
		}
		if cpuFilter != "" {
			cpuFilter += ","
		}
		return []encodeAttempt{
			{"", []string{"-xerror", "-hwaccel", "videotoolbox", "-hwaccel_output_format", "videotoolbox_vld"}, gpuFilter, a.Encoder},
			{"VideoToolbox hardware decoding/filtering failed; retrying with CPU decoding and scaling", nil, cpuFilter + "format=nv12", a.Encoder},
		}
	case "h264_vaapi":
		gpuFilter := ""
		if video.Height > tier.Height {
			gpuFilter = fmt.Sprintf("scale_vaapi=w=-2:h=%d:format=nv12", tier.Height)
		} else if video.Pixel != "yuv420p" && video.Pixel != "nv12" {
			gpuFilter = "scale_vaapi=format=nv12"
		}
		upload := "format=nv12,hwupload"
		if cpuFilter != "" {
			upload = cpuFilter + "," + upload
		}
		return []encodeAttempt{
			{"", []string{"-xerror", "-vaapi_device", a.Device, "-hwaccel", "vaapi", "-hwaccel_output_format", "vaapi"}, gpuFilter, a.Encoder},
			{"VA-API hardware decoding/filtering failed; retrying with CPU decoding and scaling", []string{"-vaapi_device", a.Device}, upload, a.Encoder},
			{"VA-API encoding failed; retrying with CPU decoding, scaling, and encoding", nil, cpuFilter, "libx264"},
		}
	default:
		return []encodeAttempt{{Encoder: "libx264", Filter: cpuFilter}}
	}
}

func (a *App) encodeArgs(attempt encodeAttempt, source, output string) []string {
	args := []string{"-nostdin", "-y"}
	args = append(args, attempt.Input...)
	args = append(args, "-i", source, "-map", "0:v:0", "-map", "0:a:0?", "-c:v", attempt.Encoder,
		"-b:v", fmt.Sprintf("%dk", a.Config.Tier.Kbps), "-fpsmax", "30", "-tag:v", "avc1")
	switch attempt.Encoder {
	case "libx264":
		preset := "fast"
		if a.Config.Fast {
			preset = "veryfast"
		}
		args = append(args, "-preset", preset, "-pix_fmt", "yuv420p")
	case "h264_videotoolbox":
		if a.Config.Fast {
			args = append(args, "-prio_speed", "1")
		}
	}
	if attempt.Filter != "" {
		args = append(args, "-vf", attempt.Filter)
	}
	return append(args, "-c:a", "copy", output)
}
