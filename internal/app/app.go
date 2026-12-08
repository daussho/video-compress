package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/daussho/video-compress/completions"
)

const minInputSize = 50 * 1024 * 1024

type App struct {
	Config  Config
	Out     io.Writer
	Err     io.Writer
	OS      string
	Root    string
	Encoder string
	Device  string
	Rows    []Result
}

type Candidate struct {
	Path  string
	Info  os.FileInfo
	Media Media
}

type Result struct {
	Candidate
	Status  string
	Message string
	Before  int64
	After   int64
}

func Run(ctx context.Context, args []string, out, stderr io.Writer, version string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(out, usage)
		return 0
	}
	config, err := Parse(args)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if config.Autocomplete != "" {
		script, err := completions.Script(config.Autocomplete)
		if err == nil {
			_, err = out.Write(script)
		}
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	if config.ShowVersion {
		fmt.Fprintln(out, "vcompress", version)
		return 0
	}
	if config.Update {
		if err := Update(ctx, version, out); err != nil {
			fmt.Fprintln(stderr, "Update failed:", err)
			if ctx.Err() != nil {
				return 130
			}
			return 1
		}
		return 0
	}
	a := &App{Config: config, Out: out, Err: stderr, OS: runtime.GOOS}
	if a.OS != "darwin" && a.OS != "linux" {
		fmt.Fprintln(stderr, "Supported systems: macOS and Linux")
		return 1
	}
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if config.CheckGPU && tool == "ffprobe" {
			continue
		}
		if _, err := exec.LookPath(tool); err != nil {
			fmt.Fprintln(stderr, "Missing command:", tool)
			return 1
		}
	}
	if config.CheckGPU {
		if err := a.diagnose(ctx); err != nil {
			fmt.Fprintln(stderr, err)
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				return 130
			}
			return 1
		}
		return 0
	}
	if err := a.run(ctx); err != nil {
		fmt.Fprintln(stderr, err)
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			fmt.Fprintln(stderr, "Interrupted. No further files will be processed.")
			a.report()
			return 130
		}
		a.report()
		return 1
	}
	a.report()
	for _, row := range a.Rows {
		if row.Status == "failed" {
			return 1
		}
	}
	return 0
}

func (a *App) run(ctx context.Context) error {
	target, err := filepath.Abs(a.Config.Target)
	if err != nil {
		return err
	}
	info, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if a.Config.Remux {
		return a.runRemux(ctx, target, info.IsDir())
	}
	a.Root = target
	if !info.IsDir() {
		a.Root = filepath.Dir(target)
	}
	a.Root, err = filepath.EvalSymlinks(a.Root)
	if err != nil {
		return err
	}
	if err := a.selectEncoder(ctx); err != nil {
		return err
	}
	fmt.Fprintln(a.Out, "Video encoder:", a.Encoder)
	fmt.Fprintf(a.Out, "Tier: %s (H.264, max %dp, %d kb/s, max 30 fps)\n",
		a.Config.Tier.Name, a.Config.Tier.Height, a.Config.Tier.Kbps)
	if a.Config.DryRun {
		fmt.Fprintln(a.Out, "Dry run: no videos encoded or changed. GPU availability is not verified.")
		fmt.Fprintln(a.Out, "Estimates exclude container overhead; unknown estimates are shown as -.")
	}
	if _, err := readCache(a.Root); err != nil {
		fmt.Fprintln(a.Err, "Warning: skip cache unavailable:", err)
	}
	if !info.IsDir() {
		row := a.inspect(ctx, target)
		if row.Status == "candidate" && !a.Config.DryRun {
			row = a.compress(ctx, row)
		}
		a.record(row)
		if row.Status == "interrupted" {
			return context.Canceled
		}
		return ctx.Err()
	}
	paths, err := snapshot(ctx, target, a.Config.Recursive, videoExtension)
	if err != nil {
		return err
	}
	fmt.Fprintln(a.Out, "Scanning with 4 workers...")
	pending := []Result{}
	for index := 0; index < len(paths); {
		if err := ctx.Err(); err != nil {
			return err
		}
		count := 4
		if !a.Config.DryRun && count > 10-len(pending) {
			count = 10 - len(pending)
		}
		if count > len(paths)-index {
			count = len(paths) - index
		}
		scanned := make([]Result, count)
		var workers sync.WaitGroup
		for worker := 0; worker < count; worker++ {
			workers.Add(1)
			go func(i int, path string) {
				defer workers.Done()
				scanned[i] = a.inspect(ctx, path)
			}(worker, paths[index+worker])
		}
		workers.Wait()
		index += count
		for _, row := range scanned {
			if row.Status == "candidate" && !a.Config.DryRun {
				pending = append(pending, row)
			} else {
				a.record(row)
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(pending) == 10 || index == len(paths) {
			if len(pending) > 0 {
				fmt.Fprintf(a.Out, "Compressing batch: %d eligible files.\n", len(pending))
			}
			for _, row := range pending {
				if err := ctx.Err(); err != nil {
					return err
				}
				row = a.compress(ctx, row)
				a.record(row)
				if row.Status == "interrupted" {
					return context.Canceled
				}
			}
			pending = nil
		}
	}
	return ctx.Err()
}

func snapshot(ctx context.Context, directory string, recursive bool, matches func(string) bool) ([]string, error) {
	file, err := os.Open(directory)
	if err != nil {
		return nil, err
	}
	entries, err := file.Readdir(-1)
	file.Close()
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		path := filepath.Join(directory, entry.Name())
		if entry.IsDir() && recursive {
			children, err := snapshot(ctx, path, true, matches)
			if err != nil {
				return nil, err
			}
			paths = append(paths, children...)
		} else if entry.Mode().IsRegular() && matches(entry.Name()) {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

func videoExtension(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".mov", ".mkv", ".webm", ".m4v", ".avi", ".mpg", ".mpeg", ".ts", ".mts", ".m2ts":
		return true
	}
	return false
}

func (a *App) inspect(ctx context.Context, path string) Result {
	r := Result{Candidate: Candidate{Path: path}, Status: "failed", Before: -1, After: -1}
	if err := ctx.Err(); err != nil {
		r.Status = "interrupted"
		return r
	}
	info, err := os.Lstat(path)
	if err != nil {
		r.Message = err.Error()
		return r
	}
	r.Info, r.Before = info, info.Size()
	base := filepath.Base(path)
	if strings.Contains(base, ".part.") || strings.HasSuffix(strings.TrimSuffix(base, filepath.Ext(base)), "_out") {
		r.Status, r.Message = "skipped", "generated file"
		return r
	}
	if !info.Mode().IsRegular() {
		r.Message = "not a regular, non-symlink file"
		return r
	}
	output, part := outputs(path)
	for _, name := range []string{output, part} {
		if st, err := os.Lstat(name); err == nil && !st.Mode().IsRegular() {
			r.Message = "refusing non-regular output: " + name
			return r
		}
	}
	if validVideo(ctx, output) {
		r.Status, r.Message = "skipped", "valid output already exists"
		if st, err := os.Stat(output); err == nil {
			r.After = st.Size()
		}
		return r
	}
	if info.Size() == 0 {
		r.Message = "empty input"
		return r
	}
	if info.Size() < minInputSize {
		r.Status, r.Message = "skipped", "file smaller than 50 MiB"
		return r
	}
	if a.cached(path, info) {
		r.Status, r.Message = "skipped", "previous compression saved below 20%"
		return r
	}
	r.Media, err = probe(ctx, path)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			r.Status = "interrupted"
		}
		r.Message = err.Error()
		return r
	}
	video := r.Media.video()
	if video.Width <= 0 || video.Height <= 0 {
		r.Message = "invalid video dimensions"
		return r
	}
	bitrate := number(video.BitRate)
	if bitrate <= 0 {
		r.Status, r.Message = "skipped", "unknown video bitrate"
		return r
	}
	if bitrate <= float64(a.Config.Tier.Kbps*1000) {
		r.Status, r.Message = "skipped", "video bitrate at or below tier target"
		return r
	}
	r.After = r.Media.estimate(a.Config.Tier)
	if r.After >= 0 && float64(r.After) > float64(info.Size())*0.8 {
		r.Status, r.Message = "skipped", "estimated savings below 20%"
		return r
	}
	r.Status = "candidate"
	return r
}

func (a *App) compress(ctx context.Context, r Result) Result {
	fail := func(err error) Result {
		r.Status, r.Message, r.After = "failed", err.Error(), -1
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			r.Status = "interrupted"
		}
		return r
	}
	info, err := os.Lstat(r.Path)
	if err != nil {
		return fail(err)
	}
	if !unchanged(r.Info, info) {
		r = a.inspect(ctx, r.Path)
		if r.Status != "candidate" {
			return r
		}
	}
	source, err := os.Open(r.Path)
	if err != nil {
		return fail(err)
	}
	defer source.Close()
	if err := syscall.Flock(int(source.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fail(fmt.Errorf("input is already being encoded: %w", err))
	}
	defer syscall.Flock(int(source.Fd()), syscall.LOCK_UN)
	opened, err := source.Stat()
	if err != nil || !unchanged(r.Info, opened) {
		return fail(fmt.Errorf("input changed before encoding"))
	}
	output, _ := outputs(r.Path)
	temporary, err := os.CreateTemp(filepath.Dir(output), "."+filepath.Base(output)+".*.part.mp4")
	if err != nil {
		return fail(err)
	}
	part := temporary.Name()
	temporary.Close()
	start := time.Now()
	fmt.Fprintln(a.Out, "Compressing:", displayPath(r.Path))
	attempts := a.attempts(r.Media)
	if a.Config.SegmentDuration > 0 {
		if err := a.encodeMultiGPU(ctx, r, part); err == nil {
			attempts = nil
		} else if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return fail(err)
		} else {
			fmt.Fprintf(a.Err, "Multi-GPU unavailable (%v); using normal encoding for %s\n", err, displayPath(r.Path))
		}
	}
	for index, attempt := range attempts {
		if attempt.Message != "" {
			fmt.Fprintln(a.Err, attempt.Message+":", displayPath(r.Path))
		}
		err = a.encode(ctx, a.encodeArgs(attempt, r.Path, part), r.Media.duration())
		if err == nil {
			break
		}
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return fail(err)
		}
		if index == len(attempts)-1 {
			return fail(fmt.Errorf("compression failed, partial output retained at %s: %w", part, err))
		}
	}
	if !validVideo(ctx, part) {
		return fail(fmt.Errorf("invalid output retained at %s", part))
	}
	outInfo, err := os.Stat(part)
	if err != nil {
		return fail(err)
	}
	current, err := os.Lstat(r.Path)
	if err != nil || !unchanged(r.Info, current) {
		return fail(fmt.Errorf("input changed during encoding, original kept; output retained at %s", part))
	}
	if float64(outInfo.Size()) > float64(r.Before)*0.8 {
		// A single-device fallback does not predict the savings of a later segmented run.
		if a.Config.SegmentDuration == 0 || attempts == nil {
			if err := a.saveSkip(ctx, r.Candidate, outInfo.Size()); err != nil {
				fmt.Fprintln(a.Err, "Warning: skip cache unavailable:", err)
			}
		}
		if err := os.Remove(part); err != nil {
			return fail(err)
		}
		r.Status, r.Message, r.After = "skipped", "actual savings below 20%, original kept", -1
		return r
	}
	if err := preserveTimes(ctx, a, r.Info, part); err != nil {
		return fail(err)
	}
	// Serialize publication with other vcompress processes using this directory.
	lock, err := lockDirectory(ctx, filepath.Dir(output))
	if err != nil {
		return fail(err)
	}
	defer unlockDirectory(lock)
	current, err = os.Lstat(r.Path)
	if err != nil || !unchanged(r.Info, current) {
		return fail(fmt.Errorf("input changed before publication; original kept"))
	}
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	if st, err := os.Lstat(output); err == nil {
		if !st.Mode().IsRegular() {
			return fail(fmt.Errorf("refusing non-regular output: %s", output))
		}
		if validVideo(ctx, output) {
			_ = os.Remove(part)
			r.Status, r.Message, r.After = "skipped", "valid output already exists", st.Size()
			return r
		}
	} else if !os.IsNotExist(err) {
		return fail(err)
	}
	if err := os.Rename(part, output); err != nil {
		return fail(err)
	}
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	if err := os.Remove(r.Path); err != nil {
		return fail(fmt.Errorf("output published, could not delete original: %w", err))
	}
	r.Status, r.After = "compressed", outInfo.Size()
	if a.Config.Verbose {
		fmt.Fprintf(a.Out, "Output: %s\nElapsed: %s\nDeleted original: %s\n",
			displayPath(output), time.Since(start).Round(time.Millisecond), displayPath(r.Path))
	}
	return r
}
