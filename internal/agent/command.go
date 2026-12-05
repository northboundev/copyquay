package agent

import (
	"bytes"
	"context"
	"os/exec"
	"time"
)

func clipboardOutput(timeout time.Duration, limit int, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	out := limitedBuffer{limit: limit}
	cmd.Stdout = &out
	err := cmd.Run()
	if out.overflow {
		return nil, errLargeImage
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return out.buf.Bytes(), err
}

func clipboardInput(data []byte, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = bytes.NewReader(data)
	return cmd.Run()
}
