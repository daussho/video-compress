package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (a *App) runRemux(ctx context.Context, target string, directory bool) error {
	isTS := func(path string) bool { return strings.EqualFold(filepath.Ext(path), ".ts") }
	paths := []string{target}
	if directory {
		var err error
		paths, err = snapshot(ctx, target, a.Config.Recursive, isTS)
		if err != nil {
			return err
		}
	} else if !isTS(target) {
		return fmt.Errorf("--remux requires a .ts file or directory")
	}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		row := a.remux(ctx, path)
		a.record(row)
		if row.Status == "interrupted" {
			return context.Canceled
		}
	}
	return ctx.Err()
}

func (a *App) remux(ctx context.Context, path string) Result {
	r := Result{Candidate: Candidate{Path: path}, Before: -1, After: -1}
	fail := func(err error) Result {
		r.Status, r.Message = "failed", err.Error()
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			r.Status = "interrupted"
		}
		return r
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fail(err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fail(fmt.Errorf("input must be a non-empty regular file"))
	}
	r.Before = info.Size()
	output := strings.TrimSuffix(path, filepath.Ext(path)) + ".mp4"
	if _, err := os.Lstat(output); err == nil {
		r.Status, r.Message = "skipped", "output already exists: "+displayPath(output)
		return r
	} else if !os.IsNotExist(err) {
		return fail(err)
	}
	if a.Config.DryRun {
		r.Status, r.Message = "candidate", "would remux to "+displayPath(output)
		return r
	}

	temporary, err := os.CreateTemp(filepath.Dir(output), ".vcompress-*.part.mp4")
	if err != nil {
		return fail(err)
	}
	part := temporary.Name()
	defer func() {
		if err := os.Remove(part); err != nil {
			fmt.Fprintln(a.Err, "Warning: could not remove temporary remux output:", err)
		}
	}()
	if err := temporary.Close(); err != nil {
		return fail(err)
	}
	fmt.Fprintln(a.Out, "Remuxing:", displayPath(path))
	args := []string{"-nostdin", "-y", "-xerror", "-i", path, "-map", "0:v", "-map", "0:a?", "-c", "copy", "-movflags", "+faststart", part}
	if err := a.encode(ctx, args, 0); err != nil {
		return fail(fmt.Errorf("remux failed: %w", err))
	}
	if _, err := probe(ctx, part); err != nil {
		return fail(err)
	}
	outInfo, err := os.Stat(part)
	if err != nil {
		return fail(err)
	}
	current, err := os.Lstat(path)
	if err != nil || !unchanged(info, current) {
		return fail(fmt.Errorf("input changed during remux"))
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	// Publish the complete MP4 without replacing a destination created during remux.
	if err := os.Link(part, output); os.IsExist(err) {
		r.Status, r.Message = "skipped", "output already exists: "+displayPath(output)
		return r
	} else if err != nil {
		return fail(fmt.Errorf("publish remux output: %w", err))
	}
	r.Status, r.Message, r.After = "remuxed", "output: "+displayPath(output), outInfo.Size()
	return r
}
