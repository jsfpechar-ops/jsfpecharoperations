package mcp

import (
	"bufio"
	"context"
	"io"
	"strings"
)

// ServeStdio reads newline-delimited JSON-RPC 2.0 requests from in and writes
// JSON-RPC 2.0 responses to out, scoped strictly to ownerID.
func (s *Server) ServeStdio(ctx context.Context, ownerID int64, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64<<10), 2<<20)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		resp, hasReply := s.HandleRPC(ctx, ownerID, []byte(line))
		if !hasReply {
			continue
		}
		if _, err := out.Write(append(resp, '\n')); err != nil {
			return err
		}
	}
	return scanner.Err()
}
