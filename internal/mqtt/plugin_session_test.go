package mqtt

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
	"smarthome/internal/secrets"
	"smarthome/internal/settings"
)

// TestPluginSessionWelcomeCarriesMQTT: a plugin with needs: [mqtt] gets
// credentials in Welcome that connect to the real broker; once its session
// ended they no longer do.
func TestPluginSessionWelcomeCarriesMQTT(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	b := startBroker(t, db, "")

	root, err := os.MkdirTemp("/tmp", "sh") // short: Unix socket path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	dir := filepath.Join(root, "p", "z2m")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "id: z2m\nname: {de: z2m, en: z2m}\nversion: 1.0.0\nprotocol: 1\nexecutable: run\nbuiltin: true\n" +
		"needs: [mqtt]\nmqtt_topics: [zigbee2mqtt]\n"
	for name, body := range map[string]string{"plugin.yaml": manifest, "run": "#!/bin/sh\nexec sleep 60\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	bus := events.New()
	ident := identity.NewService(db, bus)
	pst := policy.NewStore(db, bus)
	eng := policy.NewEngine(pst, policy.NewIdentityLookup(ident), nil)
	engCtx, cancel := context.WithCancel(ctx)
	engDone := make(chan struct{})
	go func() { eng.Run(engCtx); close(engDone) }()
	t.Cleanup(func() { cancel(); <-engDone })
	reg := devices.NewRegistry(db, bus, eng, pst)
	box, err := secrets.LoadOrCreate(filepath.Join(root, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	st := settings.New(db)
	plugins.RegisterSettings(st)
	devices.RegisterSettings(st)
	host := plugins.NewHost(plugins.HostConfig{BundledDirs: []string{filepath.Join(root, "p")},
		RunDir: filepath.Join(root, "run"), DataDir: filepath.Join(root, "data"), DB: db, Settings: st},
		reg, box, bus, plugins.ExecLauncher{})
	host.UseMQTT(b)
	if err := host.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Stop)

	sock := filepath.Join(root, "run", "z2m.sock")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no socket")
		}
		time.Sleep(10 * time.Millisecond)
	}
	conn, err := grpc.NewClient("unix://"+sock, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	sctx, scancel := context.WithTimeout(ctx, 10*time.Second)
	defer scancel()
	stream, err := pluginpb.NewCoreClient(conn).Session(sctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_Hello{
		Hello: &pluginpb.Hello{ProtocolVersion: 1, PluginId: "z2m"}}}); err != nil {
		t.Fatal(err)
	}
	msg, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	acc := msg.GetWelcome().GetMqtt()
	if acc == nil || acc.GetUrl() != b.LocalURL() {
		t.Fatalf("welcome mqtt = %v", acc)
	}
	c, _, err := connect(addr(b), acc.GetUsername(), acc.GetPassword(), "z2m-test")
	if err != nil {
		t.Fatalf("issued credentials refused: %v", err)
	}
	c.Disconnect(0)

	scancel() // session ends
	deadline = time.Now().Add(10 * time.Second)
	for {
		if c, _, err := connect(addr(b), acc.GetUsername(), acc.GetPassword(), "z2m-test2"); err != nil {
			break
		} else {
			c.Disconnect(0)
		}
		if time.Now().After(deadline) {
			t.Fatal("credentials still valid after the session ended")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
