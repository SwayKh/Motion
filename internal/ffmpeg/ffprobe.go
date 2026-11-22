package ffmpeg

import (
	"context"
	"fmt"
	"os/exec"
	"time"
)

// defaultProbeTimeout bounds a single FFprobe invocation. Without it a crafted
// or corrupt file could hang an upload request or a job worker forever.
const defaultProbeTimeout = 30 * time.Second

// GetMetadata probes the input with the default timeout.
func (p *Processor) GetMetadata() (string, error) {
	return p.GetMetadataContext(context.Background())
}

// GetMetadataContext probes the input and honours the caller's deadline (plus a
// hard 30 second cap). Network protocols are disabled: Motion only ever probes
// local files.
func (p *Processor) GetMetadataContext(ctx context.Context) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, defaultProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(
		probeCtx,
		"ffprobe",
		"-v", "error",
		"-protocol_whitelist", "file",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		p.inputPath,
	)
	// A killed ffprobe may leave a child holding the output pipe open; bound
	// how long Wait will wait for the pipes after the process is signalled.
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if err != nil {
		if probeCtx.Err() != nil {
			return "", fmt.Errorf("ffprobe timed out: %w", probeCtx.Err())
		}
		return "", fmt.Errorf("ffprobe metadata: %w", err)
	}
	return string(out), nil
}
