package app

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const repository = "daussho/video-compress"

var releaseTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:-[a-zA-Z0-9.-]+)?$`)

type release struct {
	Tag string `json:"tag_name"`
}

func fetch(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "vcompress")
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %s", url, response.Status)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("download exceeds size limit")
	}
	return data, err
}

func checksum(data []byte, filename string) (string, error) {
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == filename {
			if decoded, err := hex.DecodeString(fields[0]); err == nil && len(decoded) == sha256.Size {
				return strings.ToLower(fields[0]), nil
			}
		}
	}
	return "", fmt.Errorf("checksum missing or invalid for %s", filename)
}

func replaceExecutable(path string, data []byte, expected string) error {
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != expected {
		return fmt.Errorf("checksum mismatch, installed binary kept")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to replace non-regular executable")
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".vcompress-update-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if _, err := temp.Write(data); err != nil {
		return err
	}
	if err := temp.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil || !unchanged(info, current) {
		return fmt.Errorf("executable changed during update")
	}
	return os.Rename(temp.Name(), path)
}

func Update(ctx context.Context, version string, out io.Writer) error {
	if !releaseTag.MatchString(version) {
		return fmt.Errorf("development build; rebuild with install.sh from your checkout")
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	lock, err := lockDirectory(ctx, filepath.Dir(path))
	if err != nil {
		return err
	}
	defer unlockDirectory(lock)
	client := &http.Client{Timeout: 2 * time.Minute}
	data, err := fetch(ctx, client, "https://api.github.com/repos/"+repository+"/releases/latest", 1<<20)
	if err != nil {
		return err
	}
	var latest release
	if err := json.Unmarshal(data, &latest); err != nil {
		return err
	}
	if !releaseTag.MatchString(latest.Tag) {
		return fmt.Errorf("invalid release tag")
	}
	if latest.Tag == version {
		fmt.Fprintln(out, "Already up to date:", version)
		return nil
	}
	name := "vcompress_" + runtime.GOOS + "_" + runtime.GOARCH
	base := "https://github.com/" + repository + "/releases/download/" + latest.Tag + "/"
	checksums, err := fetch(ctx, client, base+"checksums.txt", 1<<20)
	if err != nil {
		return err
	}
	expected, err := checksum(checksums, name)
	if err != nil {
		return err
	}
	binary, err := fetch(ctx, client, base+name, 128<<20)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := replaceExecutable(path, binary, expected); err != nil {
		return err
	}
	fmt.Fprintln(out, "Updated to", latest.Tag)
	return nil
}
