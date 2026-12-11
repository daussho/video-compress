package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Subprocess helpers exercise the real command runner and filesystem operations.
func TestToolProcess(t *testing.T) {
	if os.Getenv("VCOMPRESS_TEST_HELPER") != "1" {
		return
	}
	var args []string
	tool := ""
	for i, arg := range os.Args {
		if arg == "--" {
			tool, args = os.Args[i+1], os.Args[i+2:]
			break
		}
	}
	exit := 0
	switch tool {
	case "ffmpeg":
		encoded, _ := json.Marshal(args)
		file, _ := os.OpenFile(os.Getenv("CALL_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		_, _ = file.Write(append(encoded, '\n'))
		_ = file.Close()
		if len(args) == 1 && args[0] == "-encoders" {
			if os.Getenv("NO_GPU") == "" {
				fmt.Println("h264_vaapi h264_videotoolbox")
			}
			break
		}
		output := args[len(args)-1]
		probe := contains(args, "lavfi")
		if probe && os.Getenv("PROBE_FAIL") != "" {
			fmt.Fprintln(os.Stderr, "simulated hardware error")
			exit = 1
			break
		}
		if !probe && contains(args, "-hwaccel") && os.Getenv("DECODE_FAIL") != "" {
			exit, _ = strconv.Atoi(os.Getenv("DECODE_FAIL"))
			break
		}
		if !probe && contains(args, "h264_vaapi") && os.Getenv("GPU_ENCODE_FAIL") != "" {
			exit = 1
			break
		}
		if !probe && os.Getenv("ENCODE_BLOCK") != "" {
			_ = os.WriteFile(os.Getenv("ENCODE_BLOCK"), []byte("ready"), 0600)
			time.Sleep(time.Minute)
		}
		if !probe && os.Getenv("ENCODE_FAIL") != "" {
			exit = 1
			break
		}
		if !probe && os.Getenv("CHANGE_INPUT") != "" {
			input := args[argIndex(args, "-i")+1]
			file, _ := os.OpenFile(input, os.O_APPEND|os.O_WRONLY, 0600)
			_, _ = file.WriteString("changed")
			_ = file.Close()
		}
		if contains(args, "-progress") {
			fmt.Print("out_time_us=4000000\nspeed=2x\nprogress=continue\nprogress=end\n")
		}
		if output != "-" {
			content := []byte("encoded")
			if os.Getenv("INVALID_OUTPUT") != "" {
				content = nil
			}
			if err := os.WriteFile(output, content, 0600); err != nil {
				exit = 1
			}
			if os.Getenv("LARGE_OUTPUT") != "" && !probe {
				_ = os.Truncate(output, 49*1024*1024)
			}
		}
	case "ffprobe":
		path := args[len(args)-1]
		if _, err := os.Stat(path); err != nil {
			exit = 1
			break
		}
		if markerDir := os.Getenv("PARALLEL_PROBES"); markerDir != "" && !strings.Contains(path, ".part.") {
			_ = os.WriteFile(filepath.Join(markerDir, filepath.Base(path)), nil, 0600)
			deadline := time.Now().Add(10 * time.Second)
			for {
				markers, _ := os.ReadDir(markerDir)
				if len(markers) >= 2 {
					break
				}
				if time.Now().After(deadline) {
					os.Exit(1)
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		bitrate := "2000000"
		if value := os.Getenv("VIDEO_BITRATE"); value != "" {
			bitrate = value
		}
		duration := "10"
		if value := os.Getenv("DURATION"); value != "" {
			duration = value
		}
		fmt.Printf(`{"streams":[{"codec_type":"video","codec_name":"hevc","width":1920,"height":1080,"pix_fmt":"yuv420p","bit_rate":%q},{"codec_type":"audio","codec_name":"aac","bit_rate":"128000"}],"format":{"duration":%q}}`, bitrate, duration)
	case "curl":
		fixtures := os.Getenv("INSTALL_FIXTURES")
		if contains(args, "-w") {
			fmt.Print("https://github.com/daussho/video-compress/releases/tag/v0.4.0")
			break
		}
		url := ""
		for _, arg := range args {
			if strings.HasPrefix(arg, "https://") {
				url = arg
			}
		}
		data, err := os.ReadFile(filepath.Join(fixtures, filepath.Base(url)))
		if err != nil {
			os.Exit(22)
		}
		if err := os.WriteFile(args[argIndex(args, "-o")+1], data, 0600); err != nil {
			os.Exit(1)
		}
	case "SetFile":
	}
	os.Exit(exit)
}

func contains(args []string, want string) bool {
	return argIndex(args, want) >= 0
}

func argIndex(args []string, want string) int {
	for i, arg := range args {
		if arg == want {
			return i
		}
	}
	return -1
}

type fixture struct {
	dir, source, log, device string
}

func fakeTools(t *testing.T) fixture {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	executable, _ := os.Executable()
	for _, tool := range []string{"ffmpeg", "ffprobe", "SetFile", "curl"} {
		script := fmt.Sprintf("#!/bin/sh\nexec %q -test.run=TestToolProcess -- %s \"$@\"\n", executable, tool)
		if err := os.WriteFile(filepath.Join(bin, tool), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("VCOMPRESS_TEST_HELPER", "1")
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	log := filepath.Join(dir, "calls.jsonl")
	device := filepath.Join(dir, "render device")
	_ = os.WriteFile(device, nil, 0600)
	t.Setenv("CALL_LOG", log)
	t.Setenv("VCOMPRESS_VAAPI_DEVICE", device)
	source := filepath.Join(dir, "source with spaces.mp4")
	writeSource(t, source)
	return fixture{dir, source, log, device}
}

func writeSource(t *testing.T, path string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(minInputSize); err != nil {
		t.Fatal(err)
	}
	file.Close()
	old := time.Unix(1577836800, 123456000)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func calls(t *testing.T, path string) [][]string {
	t.Helper()
	data, _ := os.ReadFile(path)
	var result [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var args []string
		if err := json.Unmarshal([]byte(line), &args); err != nil {
			t.Fatal(err)
		}
		result = append(result, args)
	}
	return result
}

func TestTiersAndParsing(t *testing.T) {
	for _, test := range []struct {
		tier         string
		height, kbps int
	}{{"compact", 480, 800}, {"balanced", 540, 1100}, {"detail", 720, 2200}} {
		config, err := Parse([]string{"file.mp4", "--tier", test.tier, "--recursive"})
		if err != nil || config.Tier.Height != test.height || config.Tier.Kbps != test.kbps || !config.Recursive {
			t.Fatalf("%+v: %v", config, err)
		}
	}
	for _, args := range [][]string{{}, {"--tier"}, {"--tier", "bad"}, {"--bogus"}, {"a", "b"}, {"--update", "a"}, {"--check-gpu", "a"}} {
		if _, err := Parse(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	c, err := Parse([]string{"--tier=detail", "--check-gpu"})
	if err != nil || c.Tier.Name != "detail" {
		t.Fatal(c, err)
	}
}

func TestDryRunAllTiers(t *testing.T) {
	f := fakeTools(t)
	t.Setenv("VIDEO_BITRATE", "3000000")
	for _, tier := range []string{"compact", "balanced", "detail"} {
		var out, stderr bytes.Buffer
		code := Run(context.Background(), []string{f.source, "--tier", tier, "--dry-run"}, &out, &stderr, "dev")
		if code != 0 || !strings.Contains(out.String(), "1 candidates, 0 skipped, 0 failed") ||
			!strings.Contains(out.String(), "Estimated totals for 1 of 1") {
			t.Fatalf("%s: code %d\n%s\n%s", tier, code, &out, &stderr)
		}
	}
	for _, call := range calls(t, f.log) {
		if contains(call, "-i") {
			t.Fatalf("dry run encoded: %v", call)
		}
	}
	if _, err := os.Stat(f.source); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, ".vcompress-skips.json")); !os.IsNotExist(err) {
		t.Fatal("dry run changed skip cache")
	}
}

func TestSuccessfulEncodePreservesTimeAndReportsSavings(t *testing.T) {
	f := fakeTools(t)
	before, _ := os.Stat(f.source)
	var out, stderr bytes.Buffer
	code := Run(context.Background(), []string{f.source}, &out, &stderr, "dev")
	if code != 0 {
		t.Fatalf("%d\n%s\n%s", code, &out, &stderr)
	}
	output, _ := outputs(f.source)
	after, err := os.Stat(output)
	if err != nil || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("timestamp lost: %v", err)
	}
	if _, err := os.Stat(f.source); !os.IsNotExist(err) {
		t.Fatal("source was not deleted")
	}
	if !strings.Contains(out.String(), "Total saved: 50.00 MiB") || !strings.Contains(stderr.String(), "ETA: 00:00:03") {
		t.Fatal(out.String(), stderr.String())
	}
	encodes := calls(t, f.log)
	last := encodes[len(encodes)-1]
	if !contains(last, "1100k") || !contains(last, "avc1") {
		t.Fatal(last)
	}
}

func TestFallbacksAndInterruptExitCodes(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		for _, status := range []string{"1", "130", "255"} {
			t.Run(platform+status, func(t *testing.T) {
				f := fakeTools(t)
				t.Setenv("DECODE_FAIL", status)
				tier, _ := Parse([]string{f.source})
				var out, stderr bytes.Buffer
				a := &App{Config: tier, OS: platform, Out: &out, Err: &stderr}
				err := a.run(context.Background())
				if status == "1" {
					if err != nil || len(a.Rows) != 1 || a.Rows[0].Status != "compressed" {
						t.Fatalf("%v %+v %s", err, a.Rows, &stderr)
					}
					if !strings.Contains(stderr.String(), "retrying") {
						t.Fatal(&stderr)
					}
				} else {
					if err != context.Canceled || a.Rows[0].Status != "interrupted" {
						t.Fatal(err, a.Rows)
					}
					if strings.Contains(stderr.String(), "retrying") {
						t.Fatal("retried after cancellation")
					}
					if _, err := os.Stat(f.source); err != nil {
						t.Fatal("source deleted on interrupt")
					}
				}
			})
		}
	}
}

func TestFullCPUFallback(t *testing.T) {
	f := fakeTools(t)
	t.Setenv("GPU_ENCODE_FAIL", "1")
	config, _ := Parse([]string{f.source})
	var out, stderr bytes.Buffer
	a := &App{Config: config, OS: "linux", Out: &out, Err: &stderr}
	if err := a.run(context.Background()); err != nil || a.Rows[0].Status != "compressed" {
		t.Fatal(err, a.Rows, stderr.String())
	}
	list := calls(t, f.log)
	last := list[len(list)-1]
	if !contains(last, "libx264") || !contains(last, "yuv420p") || !contains(last, "scale=-2:540") || contains(last, "-hwaccel") {
		t.Fatal(last)
	}
}

func TestUnsafeAndFailedOutputsKeepSource(t *testing.T) {
	for _, kind := range []string{"symlink", "invalid", "changed", "failed", "poor-savings"} {
		t.Run(kind, func(t *testing.T) {
			f := fakeTools(t)
			output, _ := outputs(f.source)
			switch kind {
			case "symlink":
				if err := os.Symlink(f.source, output); err != nil {
					t.Fatal(err)
				}
			case "invalid":
				t.Setenv("INVALID_OUTPUT", "1")
			case "changed":
				t.Setenv("CHANGE_INPUT", "1")
			case "failed":
				t.Setenv("ENCODE_FAIL", "1")
			case "poor-savings":
				t.Setenv("LARGE_OUTPUT", "1")
			}
			var out, stderr bytes.Buffer
			code := Run(context.Background(), []string{f.source}, &out, &stderr, "dev")
			if kind == "poor-savings" {
				if code != 0 || !strings.Contains(out.String(), "actual savings below 20%") {
					t.Fatal(code, out.String(), stderr.String())
				}
			} else if code != 1 {
				t.Fatal(code, out.String(), stderr.String())
			}
			if _, err := os.Stat(f.source); err != nil {
				t.Fatal("original removed on failure")
			}
		})
	}
}

func TestLegacyCacheAndTierInvalidation(t *testing.T) {
	f := fakeTools(t)
	config, _ := Parse([]string{f.source})
	var out, stderr bytes.Buffer
	root, _ := filepath.EvalSymlinks(f.dir)
	a := &App{Config: config, Out: &out, Err: &stderr, OS: "linux", Root: root, Encoder: "h264_vaapi", Device: f.device}
	key, _ := cacheKey(root, f.source)
	info, _ := os.Stat(f.source)
	// Exact legacy JSON shape from the Bash/Python cache.
	data := fmt.Sprintf(`{"version":1,"files":{%q:{"size":%d,"mtime_ns":%d,"settings_id":%q,"output_size":49000000,"reason":"insufficient_savings"}}}`,
		key, info.Size(), info.ModTime().UnixNano(), a.settings())
	if err := os.WriteFile(filepath.Join(root, ".vcompress-skips.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if !a.cached(f.source, info) {
		t.Fatal("legacy entry not read")
	}
	a.Config.Tier = Tier{"detail", 720, 2200}
	if a.cached(f.source, info) {
		t.Fatal("cache survived tier change")
	}
	a.Config = config
	a.Encoder = "hevc_vaapi"
	if a.cached(f.source, info) {
		t.Fatal("cache survived codec change")
	}
	a.Encoder = "h264_vaapi"
	if err := a.run(context.Background()); err != nil || a.Rows[0].Status != "skipped" {
		t.Fatal(err, a.Rows)
	}
	for _, call := range calls(t, f.log) {
		if contains(call, f.source) {
			t.Fatal("cached source encoded")
		}
	}
}

func TestConcurrentCacheWritersMerge(t *testing.T) {
	f := fakeTools(t)
	second := filepath.Join(f.dir, "other.mp4")
	writeSource(t, second)
	root, _ := filepath.EvalSymlinks(f.dir)
	var workers sync.WaitGroup
	for _, path := range []string{f.source, second} {
		workers.Add(1)
		go func(path string) {
			defer workers.Done()
			info, _ := os.Lstat(path)
			a := &App{Root: root, Config: Config{Tier: Tier{"balanced", 540, 1100}}, Encoder: "libx264"}
			if err := a.saveSkip(context.Background(), Candidate{Path: path, Info: info}, 49000000); err != nil {
				t.Error(err)
			}
		}(path)
	}
	workers.Wait()
	data, err := readCache(root)
	if err != nil || len(data.Files) != 2 {
		t.Fatal(data, err)
	}
}

func TestParallelRecursiveScan(t *testing.T) {
	f := fakeTools(t)
	nested := filepath.Join(f.dir, "nested")
	_ = os.Mkdir(nested, 0700)
	second := filepath.Join(nested, "second.MOV")
	writeSource(t, second)
	markers := filepath.Join(f.dir, "markers")
	_ = os.Mkdir(markers, 0700)
	t.Setenv("PARALLEL_PROBES", markers)
	var out, stderr bytes.Buffer
	code := Run(context.Background(), []string{f.dir, "--dry-run", "--recursive"}, &out, &stderr, "dev")
	if code != 0 || !strings.Contains(out.String(), "2 candidates, 0 skipped, 0 failed") {
		t.Fatal(code, out.String(), stderr.String())
	}
}

func TestCancellationStopsActiveEncodeAndNextFile(t *testing.T) {
	f := fakeTools(t)
	second := filepath.Join(f.dir, "second.mp4")
	writeSource(t, second)
	ready := filepath.Join(f.dir, "ready")
	t.Setenv("ENCODE_BLOCK", ready)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- Run(ctx, []string{f.dir}, &out, &stderr, "dev") }()
	deadline := time.After(10 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		select {
		case code := <-done:
			t.Fatalf("exited early: %d", code)
		case <-deadline:
			t.Fatal("encode never started")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	select {
	case code := <-done:
		if code != 130 || !strings.Contains(out.String(), "interrupted") || !strings.Contains(out.String(), "Total saved:") {
			t.Fatal(code, out.String(), stderr.String())
		}
	case <-time.After(6 * time.Second):
		t.Fatal("cancel did not stop FFmpeg")
	}
	encodes := 0
	for _, call := range calls(t, f.log) {
		if contains(call, "-i") && !contains(call, "lavfi") {
			encodes++
		}
	}
	if encodes != 1 {
		t.Fatal("started more encodes", encodes)
	}
	for _, source := range []string{f.source, second} {
		if _, err := os.Stat(source); err != nil {
			t.Fatal("source removed")
		}
	}
}

func TestDiagnostics(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(strconv.FormatBool(failure), func(t *testing.T) {
			fakeTools(t)
			if failure {
				t.Setenv("DECODE_FAIL", "1")
			}
			var out, stderr bytes.Buffer
			config, _ := Parse([]string{"--check-gpu"})
			a := &App{Config: config, Out: &out, Err: &stderr, OS: "linux"}
			err := a.diagnose(context.Background())
			if failure && (err == nil || !strings.Contains(err.Error(), "hardware decoding")) {
				t.Fatal(err)
			}
			if !failure && (err != nil || !strings.Contains(out.String(), "pipeline available")) {
				t.Fatal(err, out.String(), stderr.String())
			}
		})
	}
}

func TestUpdaterChecksumAndAtomicReplacement(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "vcompress")
	_ = os.WriteFile(target, []byte("old"), 0755)
	binary := []byte("new")
	digest := sha256.Sum256(binary)
	expected := hex.EncodeToString(digest[:])
	if err := replaceExecutable(target, binary, strings.Repeat("0", 64)); err == nil {
		t.Fatal("accepted wrong checksum")
	}
	data, _ := os.ReadFile(target)
	if string(data) != "old" {
		t.Fatal("failed update changed binary")
	}
	if err := replaceExecutable(target, binary, expected); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(target)
	if string(data) != "new" {
		t.Fatal(string(data))
	}
	got, err := checksum([]byte(expected+"  vcompress_linux_amd64\n"), "vcompress_linux_amd64")
	if err != nil || got != expected {
		t.Fatal(got, err)
	}
}

func TestRemux(t *testing.T) {
	f := fakeTools(t)
	nested := filepath.Join(f.dir, "subdir")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(nested, "clip with spaces.TS")
	output := filepath.Join(nested, "clip with spaces.mp4")
	original := []byte("transport stream")
	if err := os.WriteFile(source, original, 0600); err != nil {
		t.Fatal(err)
	}
	run := func(want int, summary string, args ...string) {
		t.Helper()
		var out, stderr bytes.Buffer
		code := Run(context.Background(), append([]string{"--remux"}, args...), &out, &stderr, "test")
		if code != want || !strings.Contains(out.String()+stderr.String(), summary) {
			t.Fatalf("exit %d; stdout: %s; stderr: %s", code, &out, &stderr)
		}
	}
	run(0, "0 remuxed", f.dir)
	run(0, "1 candidates", "--recursive", "--dry-run", f.dir)
	if got := calls(t, f.log); len(got) != 0 {
		t.Fatal(got)
	}
	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		t.Fatalf("unexpected dry-run output: %v", err)
	}
	t.Setenv("ENCODE_FAIL", "1")
	run(1, "remux failed", source)
	entries, err := os.ReadDir(nested)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(source) {
		t.Fatalf("unexpected files after failure: %v, %v", entries, err)
	}
	t.Setenv("ENCODE_FAIL", "")
	run(0, "1 remuxed", "--recursive", f.dir)
	got := calls(t, f.log)
	if len(got) != 2 || !contains(got[1], "copy") || !contains(got[1], source) {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(source); err != nil || !bytes.Equal(data, original) {
		t.Fatalf("original changed: %q, %v", data, err)
	}
	if err := os.WriteFile(output, []byte("existing destination"), 0600); err != nil {
		t.Fatal(err)
	}
	run(0, "output already exists", source)
	if data, err := os.ReadFile(output); err != nil || string(data) != "existing destination" {
		t.Fatalf("destination changed: %q, %v", data, err)
	}
}

func TestRealFFmpeg(t *testing.T) {
	if os.Getenv("VCOMPRESS_INTEGRATION") != "1" {
		t.Skip("set VCOMPRESS_INTEGRATION=1 to test real FFmpeg software encoding")
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "source.mp4")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	err := command(ctx, "ffmpeg", []string{"-v", "error", "-f", "lavfi", "-i",
		"testsrc2=size=640x480:rate=30", "-t", "2", "-c:v", "libx264", "-b:v", "3000k", source}, nil, &stderr)
	if err != nil {
		t.Fatal(err, stderr.String())
	}
	// Pad only this disposable fixture to exercise the normal 50 MiB entry point.
	if err := os.Truncate(source, minInputSize); err != nil {
		t.Fatal(err)
	}
	config, _ := Parse([]string{source, "--tier", "compact"})
	var out bytes.Buffer
	a := &App{Config: config, Root: dir, OS: runtime.GOOS, Encoder: "libx264", Out: &out, Err: &stderr}
	result := a.inspect(ctx, source)
	if result.Status != "candidate" {
		t.Fatal(result)
	}
	result = a.compress(ctx, result)
	if result.Status != "compressed" {
		t.Fatal(result, stderr.String())
	}
	output, _ := outputs(source)
	media, err := probe(ctx, output)
	if err != nil || media.video().Codec != "h264" || media.video().Height != 480 {
		t.Fatal(media, err)
	}
	if err := command(ctx, "ffmpeg", []string{"-v", "error", "-xerror", "-i", output, "-f", "null", "-"}, nil, &stderr); err != nil {
		t.Fatal(err, stderr.String())
	}
}

func TestReleaseInstallerAndChecksumFailure(t *testing.T) {
	for _, broken := range []bool{false, true} {
		t.Run(strconv.FormatBool(broken), func(t *testing.T) {
			f := fakeTools(t)
			home := filepath.Join(f.dir, "home with spaces")
			_ = os.Mkdir(home, 0700)
			t.Setenv("HOME", home)
			t.Setenv("SHELL", "/bin/bash")
			fixtures := filepath.Join(f.dir, "downloads")
			_ = os.Mkdir(fixtures, 0700)
			t.Setenv("INSTALL_FIXTURES", fixtures)
			name := "vcompress_" + runtime.GOOS + "_" + runtime.GOARCH
			assets := map[string][]byte{
				name:             []byte("#!/bin/sh\nprintf 'vcompress v0.4.0\n'\n"),
				"vcompress.bash": []byte("# bash completion\n"),
				"vcompress.zsh":  []byte("# zsh completion\n"),
				"vcompress.fish": []byte("# fish completion\n"),
			}
			var checksums strings.Builder
			for name, data := range assets {
				sum := sha256.Sum256(data)
				fmt.Fprintf(&checksums, "%x  %s\n", sum, name)
				if err := os.WriteFile(filepath.Join(fixtures, name), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if broken {
				_ = os.WriteFile(filepath.Join(fixtures, name), []byte("corrupt download"), 0600)
			}
			_ = os.WriteFile(filepath.Join(fixtures, "checksums.txt"), []byte(checksums.String()), 0600)
			script, err := os.ReadFile("../../install.sh")
			if err != nil {
				t.Fatal(err)
			}
			command := exec.Command("/bin/bash")
			command.Stdin = bytes.NewReader(script)
			output, err := command.CombinedOutput()
			if broken {
				if err == nil || !bytes.Contains(output, []byte("Checksum mismatch")) {
					t.Fatalf("%v: %s", err, output)
				}
				if _, err := os.Lstat(filepath.Join(home, ".local/bin/vcompress")); !os.IsNotExist(err) {
					t.Fatal("published corrupt binary")
				}
				return
			}
			if err != nil {
				t.Fatalf("%v: %s", err, output)
			}
			link := filepath.Join(home, ".local/bin/vcompress")
			if _, err := os.Readlink(link); err != nil {
				t.Fatal(err)
			}
			installed, err := exec.Command(link, "--version").CombinedOutput()
			if err != nil || !bytes.Contains(installed, []byte("v0.4.0")) {
				t.Fatal(err, string(installed))
			}
			// Reinstalls select the completion instructions for each login shell.
			for _, shell := range []string{"bash", "zsh", "fish"} {
				t.Setenv("SHELL", "/bin/"+shell)
				command = exec.Command("/bin/bash")
				command.Stdin = bytes.NewReader(script)
				output, err := command.CombinedOutput()
				if err != nil || !bytes.Contains(output, []byte("vcompress."+shell)) {
					t.Fatal(shell, err, string(output))
				}
				if shell == "fish" && !bytes.Contains(output, []byte("fish_add_path")) {
					t.Fatal("missing Fish PATH instructions", string(output))
				}
				if _, err := os.Stat(filepath.Join(home, ".local/share/video-compress/shell/vcompress."+shell)); err != nil {
					t.Fatal(err)
				}
			}
			// A corrupt completion download must not replace the installed command.
			_ = os.WriteFile(filepath.Join(fixtures, "vcompress.fish"), []byte("corrupt completion"), 0600)
			command = exec.Command("/bin/bash")
			command.Stdin = bytes.NewReader(script)
			if output, err := command.CombinedOutput(); err == nil || !bytes.Contains(output, []byte("Checksum mismatch: vcompress.fish")) {
				t.Fatal(err, string(output))
			}
			stillInstalled, err := exec.Command(link, "--version").CombinedOutput()
			if err != nil || !bytes.Equal(installed, stillInstalled) {
				t.Fatal("checksum failure changed the installed command", err)
			}
			_ = os.Remove(link)
			_ = os.WriteFile(link, []byte("keep me"), 0700)
			command = exec.Command("/bin/bash")
			command.Stdin = bytes.NewReader(script)
			if output, err := command.CombinedOutput(); err == nil || !bytes.Contains(output, []byte("unrelated command")) {
				t.Fatal(err, string(output))
			}
			data, _ := os.ReadFile(link)
			if string(data) != "keep me" {
				t.Fatal("overwrote unrelated command")
			}
		})
	}
}

func TestCompletions(t *testing.T) {
	result, err := exec.Command("/bin/bash", "-c", `
source ../../completions/vcompress.bash
COMP_WORDS=(vcompress --tier d)
COMP_CWORD=2
_vcompress_complete
printf '%s\n' "${COMPREPLY[@]}"
`).CombinedOutput()
	if err != nil || strings.TrimSpace(string(result)) != "detail" {
		t.Fatal(err, string(result))
	}
	if path, err := exec.LookPath("zsh"); err == nil {
		result, err := exec.Command(path, "-f", "-c", `
autoload -Uz compinit
compinit -D -u
source ../../completions/vcompress.zsh
[[ "${_comps[vcompress]}" == _vcompress ]] || exit 1
_arguments() { printf '%s\n' "$@"; }
_vcompress
`).CombinedOutput()
		if err != nil || !bytes.Contains(result, []byte("(compact balanced detail)")) ||
			!bytes.Contains(result, []byte(":_files")) {
			t.Fatal(err, string(result))
		}
	}
}

func TestPipelineKeepsSmallInputsAndHandlesPixelFormats(t *testing.T) {
	for _, platform := range []string{"darwin", "linux", "software"} {
		config, _ := Parse([]string{"source"})
		encoder := map[string]string{"darwin": "h264_videotoolbox", "linux": "h264_vaapi", "software": "libx264"}[platform]
		a := &App{Config: config, Encoder: encoder, Device: "/dev/dri/renderD128"}
		media := Media{Streams: []stream{{Type: "video", Codec: "hevc", Height: 240, Width: 426, Pixel: "yuv420p"}}}
		for _, attempt := range a.attempts(media) {
			if strings.Contains(attempt.Filter, "540") {
				t.Fatalf("upscaled input: %+v", attempt)
			}
		}
		media.Streams[0].Pixel = "yuv420p10le"
		if platform == "linux" && a.attempts(media)[0].Filter != "scale_vaapi=format=nv12" {
			t.Fatal("missing 10-bit conversion")
		}
	}
}

func TestUnknownAndPoorMetadata(t *testing.T) {
	for _, test := range []struct{ name, variable, value, expected string }{
		{"unknown bitrate", "VIDEO_BITRATE", "N/A", "unknown video bitrate"},
		{"low bitrate", "VIDEO_BITRATE", "500000", "at or below tier target"},
		{"poor estimate", "DURATION", "650", "estimated savings below 20%"},
		{"unknown duration", "DURATION", "N/A", "Candidates without estimates: 1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := fakeTools(t)
			t.Setenv(test.variable, test.value)
			var out, stderr bytes.Buffer
			code := Run(context.Background(), []string{f.source, "--dry-run"}, &out, &stderr, "dev")
			if code != 0 || !strings.Contains(out.String(), test.expected) {
				t.Fatal(code, out.String(), stderr.String())
			}
		})
	}
}

func TestSourceInstallerBuildsAndReplacesLegacyLink(t *testing.T) {
	f := fakeTools(t)
	home := filepath.Join(f.dir, "source-home")
	legacyDir := filepath.Join(home, ".local/share/video-compress")
	_ = os.MkdirAll(legacyDir, 0700)
	bin := filepath.Join(home, ".local/bin")
	_ = os.MkdirAll(bin, 0700)
	legacy := filepath.Join(legacyDir, "compress.sh")
	_ = os.WriteFile(legacy, []byte("# keep old checkout"), 0700)
	_ = os.Symlink(legacy, filepath.Join(bin, "vcompress"))
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/bash")
	command := exec.Command("/bin/bash", "install.sh")
	command.Dir = "../.."
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(output))
	}
	version, err := exec.Command(filepath.Join(bin, "vcompress"), "--version").CombinedOutput()
	if err != nil || strings.TrimSpace(string(version)) != "vcompress dev" {
		t.Fatal(err, string(version))
	}
	old, _ := os.ReadFile(legacy)
	if string(old) != "# keep old checkout" {
		t.Fatal("legacy checkout changed")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestDownloadFailuresAndLimits(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		status := http.StatusOK
		if r.URL.Path == "/missing" {
			status = http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Status: http.StatusText(status),
			Body: io.NopCloser(strings.NewReader("too much data")), Header: make(http.Header)}, nil
	})}
	if _, err := fetch(context.Background(), client, "https://example.invalid/missing", 1024); err == nil {
		t.Fatal("accepted HTTP failure")
	}
	if _, err := fetch(context.Background(), client, "https://example.invalid", 2); err == nil {
		t.Fatal("ignored size limit")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fetch(ctx, client, "https://example.invalid", 1024); err == nil {
		t.Fatal("ignored cancellation")
	}
	var out bytes.Buffer
	if err := Update(context.Background(), "dev", &out); err == nil {
		t.Fatal("development build tried self-update")
	}
}

func TestCommandKillsUnresponsiveProcess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := command(ctx, "/bin/sh", []string{"-c", "trap '' INT; exec sleep 30"}, nil, nil)
	if err != context.DeadlineExceeded || time.Since(start) > 5*time.Second {
		t.Fatal(err, time.Since(start))
	}
}

func TestCacheRefusesSymlinksAndChangedInputs(t *testing.T) {
	f := fakeTools(t)
	target := filepath.Join(f.dir, "private.json")
	_ = os.WriteFile(target, []byte("keep me"), 0600)
	cachePath := filepath.Join(f.dir, ".vcompress-skips.json")
	_ = os.Symlink(target, cachePath)
	if _, err := readCache(f.dir); err == nil {
		t.Fatal("accepted symlink cache")
	}
	a := &App{Root: f.dir}
	info, _ := os.Stat(f.source)
	if err := a.saveSkip(context.Background(), Candidate{Path: f.source, Info: info}, 49000000); err == nil {
		t.Fatal("wrote through cache symlink")
	}
	data, _ := os.ReadFile(target)
	if string(data) != "keep me" {
		t.Fatal("changed symlink target")
	}
	_ = os.Remove(cachePath)
	_ = os.Truncate(f.source, minInputSize+1)
	if err := a.saveSkip(context.Background(), Candidate{Path: f.source, Info: info}, 49000000); err == nil {
		t.Fatal("cached changed input")
	}
}

func TestBashFlagAndEqualsCompletion(t *testing.T) {
	for _, test := range []struct{ prefix, want string }{
		{"--dr", "--dry-run"}, {"--tier=d", "--tier=detail"},
		{"--autocomplete=z", "--autocomplete=zsh"}, {"-h", "-h"},
	} {
		output, err := exec.Command("/bin/bash", "-c", `
source ../../completions/vcompress.bash
COMP_WORDS=(vcompress "$1")
COMP_CWORD=1
_vcompress_complete
printf '%s\n' "${COMPREPLY[@]}"
complete -p vcompress
`, "test", test.prefix).CombinedOutput()
		if err != nil || !bytes.Contains(output, []byte(test.want)) ||
			!bytes.Contains(output, []byte("-o default")) {
			t.Fatal(test.prefix, err, string(output))
		}
	}
}

func TestFishCompletions(t *testing.T) {
	fish, err := exec.LookPath("fish")
	if err != nil {
		t.Skip("Fish is tested in Linux CI; install fish to run locally")
	}
	for _, test := range []struct{ input, want string }{
		{"vcompress --ti", "--tier"},
		{"vcompress --tier d", "detail"},
		{"vcompress --tier=b", "balanced"},
		{"vcompress --autocomplete z", "zsh"},
		{"vcompress --autocomplete=f", "fish"},
		{"vcompress -", "--dry-run"},
	} {
		output, err := exec.Command(fish, "--no-config", "-c",
			"source ../../completions/vcompress.fish; complete -C $argv[1]", test.input).CombinedOutput()
		if err != nil || !bytes.Contains(output, []byte(test.want)) {
			t.Fatalf("%s: %v: %s", test.input, err, output)
		}
	}
	directory := t.TempDir()
	file := filepath.Join(directory, "video sample.mp4")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(fish, "--no-config", "-c",
		"source ../../completions/vcompress.fish; complete -C $argv[1]", "vcompress "+directory+"/vid").CombinedOutput()
	if err != nil || !bytes.Contains(output, []byte("video")) {
		t.Fatal(err, string(output))
	}
}

func TestAutocompleteWithoutFFmpeg(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, shell := range []string{"bash", "zsh", "fish"} {
		for _, args := range [][]string{{"--autocomplete", shell}, {"--autocomplete=" + shell}} {
			var out, stderr bytes.Buffer
			code := Run(context.Background(), args, &out, &stderr, "dev")
			expected, err := os.ReadFile("../../completions/vcompress." + shell)
			if err != nil || code != 0 || !bytes.Equal(out.Bytes(), expected) || stderr.Len() != 0 {
				t.Fatal(shell, code, err, out.String(), stderr.String())
			}
		}
	}
	for _, args := range [][]string{
		{"--autocomplete"}, {"--autocomplete", ""}, {"--autocomplete", "unknown"},
		{"--autocomplete", "zsh", "file.mp4"}, {"--autocomplete=zsh", "--update"},
		{"--tier", "detail", "--autocomplete", "zsh"},
	} {
		var out, stderr bytes.Buffer
		if code := Run(context.Background(), args, &out, &stderr, "dev"); code != 1 || out.Len() != 0 || stderr.Len() == 0 {
			t.Fatal(args, code, out.String(), stderr.String())
		}
	}
}

func TestZshAutocompleteInitializesCompinit(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("Zsh is tested in Linux CI")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	var out, stderr bytes.Buffer
	if code := Run(context.Background(), []string{"--autocomplete", "zsh"}, &out, &stderr, "dev"); code != 0 {
		t.Fatal(code, stderr.String())
	}
	script := filepath.Join(home, "vcompress.zsh")
	if err := os.WriteFile(script, out.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(zsh, "-f", "-c", `
source "$1"
(( $+functions[compdef] )) && [[ "${_comps[vcompress]}" == _vcompress ]]
`, "test", script)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatal(err, string(output))
	}
}

func TestMultiGPUOptions(t *testing.T) {
	for _, tt := range []struct {
		options []string
		want    time.Duration
	}{
		{nil, 0},
		{[]string{"--multi-gpu"}, 20 * time.Second},
		{[]string{"--multigpu", "10s"}, 10 * time.Second},
		{[]string{"--multi-gpu=30s"}, 30 * time.Second},
	} {
		config, err := Parse(append(tt.options, "video.mp4"))
		if err != nil || config.SegmentDuration != tt.want {
			t.Errorf("%v: duration %v, error %v; want %v", tt.options, config.SegmentDuration, err, tt.want)
		}
	}
	for _, args := range [][]string{
		{"--multigpu"}, {"--multigpu", "0s", "video.mp4"},
		{"--multi-gpu=1.5s", "video.mp4"}, {"--multi-gpu", "--check-gpu"},
	} {
		if _, err := Parse(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}
