// Command probe is the test plugin of the launcher tests. It does not speak
// the plugin protocol; it probes what it can reach and writes the result as
// JSON to result.json in its data directory. Its behaviour depends on its
// plugin ID (the base name of SMARTHOME_PLUGIN_DATA):
//
//	sleeper    waits until SIGTERM, then exits 0
//	ignorer    ignores SIGTERM and waits forever (must be killed)
//	any other  probes and exits 0
//
// sleeper and ignorer write the file "ready" to their data directory once
// their signal handling is set up.
//
// The data root (<data>) is two levels above SMARTHOME_PLUGIN_DATA; the
// other probed plugins are "alpha" and "beta".
package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

func errText(err error) string {
	if err == nil {
		return "ok"
	}
	switch {
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.Is(err, fs.ErrNotExist):
		return "not exist"
	}
	return err.Error()
}

func ready(data string) {
	if err := os.WriteFile(filepath.Join(data, "ready"), nil, 0o600); err != nil {
		os.Exit(2)
	}
}

func main() {
	data := os.Getenv("SMARTHOME_PLUGIN_DATA")
	id := filepath.Base(data)
	switch id {
	case "sleeper":
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGTERM)
		ready(data)
		<-ch
		return
	case "ignorer":
		signal.Ignore(syscall.SIGTERM)
		ready(data)
		select {}
	}
	root := filepath.Dir(filepath.Dir(data))
	other := "alpha"
	if id == "alpha" {
		other = "beta"
	}
	res := map[string]any{
		"uid": os.Getuid(), "gid": os.Getgid(), "env": os.Environ(),
	}
	groups, _ := os.Getgroups()
	res["groups"] = groups
	wd, _ := os.Getwd()
	res["wd"] = wd
	open := func(key, path string) {
		f, err := os.Open(path)
		if err == nil {
			f.Close()
		}
		res[key] = errText(err)
	}
	open("db", filepath.Join(root, "core", "smarthome.db"))
	open("key", filepath.Join(root, "core", "secret.key"))
	_, err := os.ReadDir(filepath.Join(root, "core"))
	res["list_core"] = errText(err)
	open("uids", filepath.Join(root, "launcher", "uids.json"))
	open("other_data", filepath.Join(root, "plugins", other, "result.json"))
	_, err = os.ReadDir(root)
	res["list_root"] = errText(err)
	_, err = os.ReadDir(filepath.Join(root, "plugins"))
	res["list_plugins"] = errText(err)
	dial := func(key, path string) {
		c, err := net.Dial("unix", path)
		if err == nil {
			c.Close()
		}
		res[key] = errText(err)
	}
	dial("own_socket", os.Getenv("SMARTHOME_PLUGIN_SOCKET"))
	dial("other_socket", filepath.Join(root, "run", "plugins", other+".sock"))
	res["write_own"] = errText(os.WriteFile(filepath.Join(data, "probe.txt"), []byte("x"), 0o600))

	b, _ := json.Marshal(res)
	if err := os.WriteFile(filepath.Join(data, "result.json"), b, 0o600); err != nil {
		os.Exit(2)
	}
}
