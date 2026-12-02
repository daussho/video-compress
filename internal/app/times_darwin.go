package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func changeTime(info os.FileInfo) int64 {
	return info.Sys().(*syscall.Stat_t).Ctimespec.Nano()
}

func preserveTimes(ctx context.Context, a *App, info os.FileInfo, output string) error {
	st := info.Sys().(*syscall.Stat_t)
	if err := os.Chtimes(output, time.Unix(st.Atimespec.Sec, st.Atimespec.Nsec), info.ModTime()); err != nil {
		return err
	}
	if _, err := exec.LookPath("SetFile"); err != nil {
		fmt.Fprintln(a.Err, "Warning: SetFile unavailable; original creation time could not be preserved.")
		return nil
	}
	birth := time.Unix(st.Birthtimespec.Sec, st.Birthtimespec.Nsec)
	return command(ctx, "SetFile", []string{"-d", birth.Local().Format("01/02/2006 15:04:05"), output}, a.Out, a.Err)
}
