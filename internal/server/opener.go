package server

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
)

func hasDisplay() bool {
	return runtime.GOOS == "darwin" || runtime.GOOS == "windows" || os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != ""
}

func openDirCommand(dir string) ([]string, error) {
	switch runtime.GOOS {
	case "darwin":
		return []string{"open", dir}, nil
	case "windows":
		return []string{"explorer", dir}, nil
	default:
		bin, err := exec.LookPath("xdg-open")
		if err != nil {
			return nil, errors.New("未找到 xdg-open，无法调用本机文件管理器")
		}
		return []string{bin, dir}, nil
	}
}

// openLocalDir launches the host OS file manager on dir in a detached session.
func openLocalDir(dir string) error {
	if !hasDisplay() {
		return errors.New("当前服务所在环境没有图形会话（如远程服务器或无桌面容器），无法直接打开本机目录")
	}
	argv, err := openDirCommand(dir)
	if err != nil {
		return err
	}
	return launchDetached(argv, dir)
}

func launchDetached(argv []string, dir string) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var errBuf strings.Builder
	cmd.Stderr = &limitedWriter{w: &errBuf, n: 4096}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			if msg := strings.TrimSpace(errBuf.String()); msg != "" {
				return fmt.Errorf("%v: %s", err, lastLines(msg, 2))
			}
			return err
		}
	case <-time.After(time.Second):
	}
	return nil
}

type limitedWriter struct {
	w interface{ WriteString(string) (int, error) }
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		_, _ = l.w.WriteString(string(p[:k]))
		l.n -= k
	}
	return len(p), nil
}

func lastLines(s string, maxLines int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) <= maxLines {
		return strings.Join(lines, " / ")
	}
	return strings.Join(lines[len(lines)-maxLines:], " / ")
}
