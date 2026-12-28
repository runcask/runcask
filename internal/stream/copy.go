// Package stream checks task cancellation between blocks of large local files.
package stream

import (
	"context"
	"io"
)

type reader struct {
	ctx context.Context
	src io.Reader
}

func (r reader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.src.Read(p)
}
func Copy(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	if ctx.Done() == nil {
		return io.Copy(dst, src)
	}
	return io.Copy(dst, reader{ctx, src})
}
