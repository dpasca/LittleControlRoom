package sessionclassify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// Codex may keep the plain rollout path in its index after compression.
// Keep that identity and always prefer the plain file if it reappears.
func openCodexRollout(ctx context.Context, path string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !strings.HasSuffix(path, ".jsonl.zst") {
		file, err := os.Open(path)
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, os.ErrNotExist) || !strings.HasSuffix(path, ".jsonl") {
			return nil, err
		}
		path += ".zst"
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	decoder, err := zstd.NewReader(file, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(64<<20))
	if err != nil {
		file.Close()
		return nil, err
	}
	return &compressedRollout{ctx: ctx, file: file, decoder: decoder}, nil
}

type compressedRollout struct {
	ctx     context.Context
	file    *os.File
	decoder *zstd.Decoder
}

func (r *compressedRollout) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.decoder.Read(p)
}

func (r *compressedRollout) Close() error {
	r.decoder.Close()
	return r.file.Close()
}

func readCodexTailLines(ctx context.Context, path string) ([]string, error) {
	stream, err := openCodexRollout(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("open session file: %w", err)
	}
	defer stream.Close()
	if file, ok := stream.(*os.File); ok {
		return readFileTailLines(file, codexTailBytes)
	}

	// Compressed streams cannot seek. Retain only the same byte window
	// used for a plain rollout, even when a tool result spans many windows.
	tail := make([]byte, codexTailBytes)
	pos, wrapped := 0, false
	for {
		n, err := stream.Read(tail[pos:])
		pos += n
		if pos == len(tail) {
			pos, wrapped = 0, true
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode session file %s: %w", path, err)
		}
	}
	if !wrapped {
		return scanTailLines(bytes.NewReader(tail[:pos]))
	}
	return scanTailLines(io.MultiReader(bytes.NewReader(tail[pos:]), bytes.NewReader(tail[:pos])))
}
