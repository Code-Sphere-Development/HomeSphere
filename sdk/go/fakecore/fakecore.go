// Package fakecore is a core with a single plugin session for SDK tests: it
// records what the plugin sends and lets the test send core messages.
package fakecore

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

// Core implements pluginpb.CoreServer. In receives the plugin's messages,
// messages put into Out are sent to the plugin.
type Core struct {
	pluginpb.UnimplementedCoreServer
	In  chan *pluginpb.PluginMessage
	Out chan *pluginpb.CoreMessage
}

// New returns a Core with buffered channels.
func New() *Core {
	return &Core{In: make(chan *pluginpb.PluginMessage, 16), Out: make(chan *pluginpb.CoreMessage, 16)}
}

// Session serves one plugin session.
func (c *Core) Session(stream pluginpb.Core_SessionServer) error {
	ctx := stream.Context()
	go func() {
		for {
			select {
			case m := <-c.Out:
				if err := stream.Send(m); err != nil {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	for {
		m, err := stream.Recv()
		if err != nil {
			return nil
		}
		select {
		case c.In <- m:
		case <-ctx.Done():
			return nil
		}
	}
}

// Next returns the next message from the plugin or fails the test after 5 s.
func (c *Core) Next(t *testing.T) *pluginpb.PluginMessage {
	t.Helper()
	select {
	case m := <-c.In:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no message from plugin")
		return nil
	}
}

// Serve serves c on lis until the returned stop function is called.
func (c *Core) Serve(lis net.Listener) (stop func()) {
	srv := grpc.NewServer()
	pluginpb.RegisterCoreServer(srv, c)
	go func() { _ = srv.Serve(lis) }()
	return srv.Stop
}

// ListenTemp creates a core listening on a fresh Unix socket (the path stays
// short enough for the OS limit) and returns it with the socket path.
func ListenTemp(t *testing.T) (*Core, string) {
	t.Helper()
	base := os.TempDir()
	if len(base) > 60 {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "sdk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "p.sock")
	lis, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	core := New()
	t.Cleanup(core.Serve(lis))
	return core, sock
}
