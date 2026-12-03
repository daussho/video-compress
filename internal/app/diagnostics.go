package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

func (a *App) stage(ctx context.Context, name string, args []string) error {
	fmt.Fprintf(a.Out, "Testing %s...\n", name)
	prefix := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-xerror", "-y"}
	if err := command(ctx, "ffmpeg", append(prefix, args...), a.Out, a.Err); err != nil {
		return fmt.Errorf("FAIL: %s: %w", name, err)
	}
	fmt.Fprintln(a.Out, "PASS:", name)
	return nil
}

func (a *App) diagnose(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "vcompress-gpu-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	sample := filepath.Join(dir, "sample.mp4")
	var input, encoding []string
	var encoder, filter string
	bitrate := fmt.Sprintf("%dk", a.Config.Tier.Kbps)
	switch a.OS {
	case "darwin":
		encoder, filter = "h264_videotoolbox", "scale_vt=320:240"
		encoding = []string{"-allow_sw", "0"}
		if err := a.stage(ctx, "H.264 hardware encoding ("+encoder+")", []string{
			"-f", "lavfi", "-i", "color=size=640x480:rate=30", "-frames:v", "3",
			"-c:v", encoder, "-allow_sw", "0", "-b:v", bitrate, sample}); err != nil {
			return err
		}
		input = []string{"-hwaccel", "videotoolbox", "-hwaccel_output_format", "videotoolbox_vld"}
	case "linux":
		encoder, filter = "h264_vaapi", "scale_vaapi=w=320:h=240:format=nv12"
		found := false
		for _, device := range devices() {
			file, err := os.OpenFile(device, os.O_RDWR, 0)
			if err != nil {
				fmt.Fprintln(a.Err, "VA-API device missing or inaccessible:", device)
				continue
			}
			file.Close()
			fmt.Fprintln(a.Out, "VA-API device:", device)
			err = a.stage(ctx, "H.264 hardware encoding ("+encoder+")", []string{
				"-vaapi_device", device, "-f", "lavfi", "-i", "color=size=640x480:rate=30",
				"-vf", "format=nv12,hwupload", "-frames:v", "3", "-c:v", encoder, "-b:v", bitrate, sample})
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err == nil {
				input = []string{"-vaapi_device", device, "-hwaccel", "vaapi", "-hwaccel_output_format", "vaapi"}
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("hardware H.264 encoding unavailable on Linux")
		}
	default:
		return fmt.Errorf("GPU diagnostics unavailable on %s", a.OS)
	}
	input = append(input, "-i", sample, "-an", "-frames:v", "3")
	if err := a.stage(ctx, "H.264 hardware decoding", appendCopy(input, "-f", "null", "-")); err != nil {
		return err
	}
	if err := a.stage(ctx, "hardware scaling", appendCopy(input, "-vf", filter, "-f", "null", "-")); err != nil {
		return err
	}
	final := appendCopy(input, "-vf", filter, "-c:v", encoder, "-b:v", bitrate)
	final = append(final, encoding...)
	if err := a.stage(ctx, "hardware decode, scale, and encode together", append(final, "-f", "null", "-")); err != nil {
		return err
	}
	fmt.Fprintln(a.Out, "Hardware H.264 pipeline available:", encoder)
	return nil
}

func appendCopy(args []string, more ...string) []string {
	return append(append([]string{}, args...), more...)
}
