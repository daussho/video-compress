package app

import (
	"context"
	"os"
	"syscall"
	"time"
)

func changeTime(info os.FileInfo) int64 {
	return info.Sys().(*syscall.Stat_t).Ctim.Nano()
}

func preserveTimes(_ context.Context, _ *App, info os.FileInfo, output string) error {
	st := info.Sys().(*syscall.Stat_t)
	return os.Chtimes(output, time.Unix(st.Atim.Sec, st.Atim.Nsec), info.ModTime())
}
