package market

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"smarthome/internal/pluginpkg"
	"smarthome/internal/plugins"
	"smarthome/internal/widgets"
)

const (
	// SecretKeyEnv holds the secret key `market sign` signs with.
	SecretKeyEnv = "SMARTHOME_MARKET_KEY"

	indexFile    = "index.json"
	sigFile      = "index.json.sig"
	fetchTimeout = 30 * time.Second
)

// errUsage marks a wrong invocation (exit status 2).
type errUsage struct{ msg string }

func (e errUsage) Error() string { return e.msg }

func usagef(format string, args ...any) error { return errUsage{fmt.Sprintf(format, args...)} }

// RunCLI runs `smarthome market <args>` and returns the exit status:
// 0 success, 1 failure, 2 wrong usage or missing key.
func RunCLI(args []string, stdout, stderr io.Writer, env func(string) string, httpc *http.Client) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	var err error
	switch args[0] {
	case "keygen":
		err = cliKeygen(args[1:], stdout, stderr)
	case "pack":
		err = cliPack(args[1:], stdout)
	case "index":
		err = cliIndex(args[1:], stdout, stderr, httpc)
	case "sign":
		err = cliSign(args[1:], stdout, env)
	case "verify":
		err = cliVerify(args[1:], stdout, httpc)
	default:
		printUsage(stderr)
		return 2
	}
	var u errUsage
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 2
	case errors.As(err, &u):
		fmt.Fprintln(stderr, "market:", err)
		return 2
	}
	fmt.Fprintln(stderr, "market:", err)
	return 1
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: smarthome market keygen (secret key on stdout, public key on stderr)")
	fmt.Fprintln(w, "       smarthome market pack DIR --type plugin|widget|template --out FILE")
	fmt.Fprintln(w, "       smarthome market index PACKAGES.yaml --out DIR")
	fmt.Fprintln(w, "       smarthome market sign DIR (key in "+SecretKeyEnv+")")
	fmt.Fprintln(w, "       smarthome market verify URL|DIR --key PUBLIC_KEY")
}

// parseArgs parses flags and exactly one positional argument, which may
// stand before, between or after the flags.
func parseArgs(fs *flag.FlagSet, args []string) (string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return "", err
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(pos) != 1 {
		return "", usagef("%s: genau ein Argument erwartet", fs.Name())
	}
	return pos[0], nil
}

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func cliKeygen(args []string, stdout, stderr io.Writer) error {
	if len(args) != 0 {
		return usagef("keygen nimmt keine Argumente")
	}
	sk, pk, err := GenerateKey()
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, sk)
	fmt.Fprintln(stderr, pk)
	fmt.Fprintln(stderr, "Schlüssel-ID:", pk.ID())
	return nil
}

func cliPack(args []string, stdout io.Writer) error {
	fs := newFlagSet("pack")
	typ := fs.String("type", "", "plugin|widget|template")
	out := fs.String("out", "", "output file")
	dir, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if *out == "" {
		return usagef("pack: --out fehlt")
	}
	var data []byte
	switch *typ {
	case TypePlugin:
		data, err = packPlugin(dir, *out)
	case TypeWidget:
		data, err = packWidget(dir)
	case TypeTemplate:
		data, err = packTemplate(dir)
	default:
		return usagef("pack: --type muss plugin, widget oder template sein")
	}
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s %d\n", sha256Hex(data), len(data))
	return nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// packPlugin checks the directory like the installer does and returns it as
// tar.gz: directories before their content (the extractor requires it),
// lexical order, no timestamps, so the same tree yields the same bytes.
func packPlugin(dir, out string) ([]byte, error) {
	m, err := plugins.LoadManifest(dir)
	if err != nil {
		return nil, err
	}
	if m.Builtin {
		return nil, errors.New("Plugins mit builtin: true sind kein Marktplatz-Paket")
	}
	if err := pluginpkg.CheckTree(dir, pluginpkg.PluginLimits); err != nil {
		return nil, err
	}
	if absOut, err := filepath.Abs(out); err == nil {
		if rel, err := filepath.Rel(m.Dir, absOut); err == nil && filepath.IsLocal(rel) {
			return nil, errors.New("--out darf nicht im Plugin-Verzeichnis liegen")
		}
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	err = filepath.WalkDir(m.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == m.Dir {
			return nil
		}
		rel, err := filepath.Rel(m.Dir, p)
		if err != nil {
			return err
		}
		hdr := &tar.Header{Name: filepath.ToSlash(rel), Format: tar.FormatPAX}
		if d.IsDir() {
			hdr.Typeflag, hdr.Mode = tar.TypeDir, 0o755
			return tw.WriteHeader(hdr)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		hdr.Typeflag, hdr.Mode, hdr.Size = tar.TypeReg, 0o644, info.Size()
		if info.Mode().Perm()&0o111 != 0 {
			hdr.Mode = 0o755
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		// The file may have grown since CheckTree; the tar writer rejects that.
		_, err = io.Copy(tw, f)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	if int64(buf.Len()) > pluginpkg.PluginLimits.MaxPacked {
		return nil, fmt.Errorf("Paket %d Byte, höchstens %d", buf.Len(), pluginpkg.PluginLimits.MaxPacked)
	}
	return buf.Bytes(), nil
}

// packWidget zips the directory (widget.yaml and its files) and runs the
// store's own package check on the result.
func packWidget(dir string) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir || d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%q ist keine reguläre Datei", p)
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: filepath.ToSlash(rel), Method: zip.Deflate})
		if err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(w, f)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if _, _, err := widgets.CheckPackage(buf.Bytes()); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// packTemplate checks the template file and returns it unchanged. Until the
// template format is validated in full it requires JSON, format 1 and an ID.
func packTemplate(path string) ([]byte, error) {
	data, err := readLimited(path, maxTemplateSize)
	if err != nil {
		return nil, err
	}
	var t struct {
		Format int    `json:"format"`
		ID     string `json:"id"`
	}
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, fmt.Errorf("Vorlage ist kein gültiges JSON: %w", err)
	}
	if t.Format != 1 {
		return nil, fmt.Errorf("Vorlagen-Format %d wird nicht unterstützt", t.Format)
	}
	if !validID(TypeTemplate, t.ID) {
		return nil, fmt.Errorf("ungültige Vorlagen-ID %q", t.ID)
	}
	return data, nil
}

func readLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readCapped(f, limit, path)
}

func readCapped(r io.Reader, limit int64, what string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s ist größer als %d Byte", what, limit)
	}
	return data, nil
}

// packages.yaml: the index shape, but artifacts and media only name a URL
// (and optionally a local file to hash instead of downloading it).
type sourceFile struct {
	Name     string          `yaml:"name"`
	Packages []sourcePackage `yaml:"packages"`
}

type sourcePackage struct {
	Type        string            `yaml:"type"`
	ID          string            `yaml:"id"`
	Name        map[string]string `yaml:"name"`
	Summary     map[string]string `yaml:"summary"`
	Description map[string]string `yaml:"description"`
	Author      string            `yaml:"author"`
	License     string            `yaml:"license"`
	Homepage    string            `yaml:"homepage"`
	Icon        *sourceMedia      `yaml:"icon"`
	Screenshots []sourceMedia     `yaml:"screenshots"`
	Rating      *sourceRating     `yaml:"rating"`
	Requires    []sourceRef       `yaml:"requires"`
	Versions    []sourceVersion   `yaml:"versions"`
}

type sourceMedia struct {
	URL  string `yaml:"url"`
	File string `yaml:"file"`
}

type sourceRating struct {
	Average float64 `yaml:"average"`
	Count   int     `yaml:"count"`
	URL     string  `yaml:"url"`
}

type sourceRef struct {
	Type string `yaml:"type"`
	ID   string `yaml:"id"`
}

type sourceVersion struct {
	Version     string            `yaml:"version"`
	Released    string            `yaml:"released"`
	MinPlatform string            `yaml:"min_platform"`
	Changelog   map[string]string `yaml:"changelog"`
	Artifacts   []sourceArtifact  `yaml:"artifacts"`
	App         any               `yaml:"app"`
}

type sourceArtifact struct {
	Platform string `yaml:"platform"`
	URL      string `yaml:"url"`
	File     string `yaml:"file"`
}

// fetcher hashes artifacts and media from a local file or a download.
type fetcher struct {
	baseDir string
	httpc   *http.Client
}

func (f fetcher) hash(url, file string, limit int64) (sum string, size int64, err error) {
	var data []byte
	if file != "" {
		if !filepath.IsAbs(file) {
			file = filepath.Join(f.baseDir, file)
		}
		data, err = readLimited(file, limit)
	} else {
		data, err = f.download(url, limit)
	}
	if err != nil {
		return "", 0, err
	}
	return sha256Hex(data), int64(len(data)), nil
}

func (f fetcher) download(url string, limit int64) ([]byte, error) {
	if url == "" {
		return nil, errors.New("weder url noch file angegeben")
	}
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := f.httpc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return readCapped(resp.Body, limit, url)
}

func (f fetcher) media(m *sourceMedia) (Media, error) {
	sum, size, err := f.hash(m.URL, m.File, MaxMediaSize)
	if err != nil {
		return Media{}, err
	}
	return Media{URL: m.URL, SHA256: sum, Size: size}, nil
}

func (f fetcher) build(src sourceFile) (Index, error) {
	idx := Index{Format: IndexFormat, Name: src.Name, Packages: []Package{}}
	for _, sp := range src.Packages {
		p := Package{
			Type: sp.Type, ID: sp.ID,
			Name: orEmpty(sp.Name), Summary: orEmpty(sp.Summary), Description: orEmpty(sp.Description),
			Author: sp.Author, License: sp.License, Homepage: sp.Homepage,
			Screenshots: []Media{}, Requires: []Ref{}, Versions: []Version{},
		}
		where := sp.Type + "/" + sp.ID
		var err error
		if sp.Icon != nil {
			m, err := f.media(sp.Icon)
			if err != nil {
				return Index{}, fmt.Errorf("%s icon: %w", where, err)
			}
			p.Icon = &m
		}
		for i, sm := range sp.Screenshots {
			m, err := f.media(&sm)
			if err != nil {
				return Index{}, fmt.Errorf("%s screenshots[%d]: %w", where, i, err)
			}
			p.Screenshots = append(p.Screenshots, m)
		}
		if r := sp.Rating; r != nil {
			p.Rating = &Rating{Average: r.Average, Count: r.Count, URL: r.URL}
		}
		for _, r := range sp.Requires {
			p.Requires = append(p.Requires, Ref(r))
		}
		limit := artifactLimit(sp.Type)
		for _, sv := range sp.Versions {
			v := Version{
				Version: sv.Version, Released: sv.Released, MinPlatform: sv.MinPlatform,
				Changelog: orEmpty(sv.Changelog), Artifacts: []Artifact{},
			}
			if sv.App != nil {
				if v.App, err = json.Marshal(sv.App); err != nil {
					return Index{}, fmt.Errorf("%s %s app: %w", where, sv.Version, err)
				}
			}
			for _, sa := range sv.Artifacts {
				sum, size, err := f.hash(sa.URL, sa.File, limit)
				if err != nil {
					return Index{}, fmt.Errorf("%s %s %s: %w", where, sv.Version, sa.Platform, err)
				}
				v.Artifacts = append(v.Artifacts, Artifact{Platform: sa.Platform, URL: sa.URL, SHA256: sum, Size: size})
			}
			p.Versions = append(p.Versions, v)
		}
		idx.Packages = append(idx.Packages, p)
	}
	return idx, nil
}

func orEmpty(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func artifactLimit(typ string) int64 {
	switch typ {
	case TypePlugin:
		return maxPluginArtifact
	case TypeWidget:
		return maxWidgetArtifact
	}
	return maxTemplateSize
}

func cliIndex(args []string, stdout, stderr io.Writer, httpc *http.Client) error {
	fs := newFlagSet("index")
	out := fs.String("out", "", "output directory")
	yamlPath, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if *out == "" {
		return usagef("index: --out fehlt")
	}
	raw, err := os.ReadFile(yamlPath)
	if err != nil {
		return err
	}
	var src sourceFile
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&src); err != nil {
		return fmt.Errorf("%s: %w", yamlPath, err)
	}
	serial, err := nextSerial(filepath.Join(*out, indexFile))
	if err != nil {
		return err
	}
	absYAML, err := filepath.Abs(yamlPath)
	if err != nil {
		return err
	}
	idx, err := fetcher{baseDir: filepath.Dir(absYAML), httpc: httpc}.build(src)
	if err != nil {
		return err
	}
	idx.Serial = serial
	idx.Generated = time.Now().UTC().Truncate(time.Second)
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if _, err := ParseIndex(data); err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*out, indexFile), data, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Seriennummer %d, %d Pakete\n", idx.Serial, len(idx.Packages))
	fmt.Fprintln(stderr, "Hinweis: "+sigFile+" ist jetzt veraltet; mit `market sign` neu signieren.")
	return nil
}

// nextSerial returns the serial of an existing index plus one, else 1.
func nextSerial(path string) (int64, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 1, nil
	}
	if err != nil {
		return 0, err
	}
	var prev struct {
		Serial int64 `json:"serial"`
	}
	if err := json.Unmarshal(data, &prev); err != nil {
		return 0, fmt.Errorf("vorhandener %s ist ungültig: %w", path, err)
	}
	return prev.Serial + 1, nil
}

func cliSign(args []string, stdout io.Writer, env func(string) string) error {
	if len(args) != 1 {
		return usagef("sign: genau ein Verzeichnis erwartet")
	}
	key := strings.TrimSpace(env(SecretKeyEnv))
	if key == "" {
		return usagef("sign: Umgebungsvariable %s mit dem privaten Schlüssel fehlt", SecretKeyEnv)
	}
	sk, err := ParseSecretKey(key)
	if err != nil {
		return usagef("sign: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(args[0], indexFile))
	if err != nil {
		return err
	}
	if _, err := ParseIndex(data); err != nil {
		return err
	}
	sig := Sign(sk, data) + "\n"
	if err := os.WriteFile(filepath.Join(args[0], sigFile), []byte(sig), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "signiert mit Schlüssel %s\n", sk.Public().ID())
	return nil
}

func cliVerify(args []string, stdout io.Writer, httpc *http.Client) error {
	fs := newFlagSet("verify")
	keyText := fs.String("key", "", "public key")
	src, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if *keyText == "" {
		return usagef("verify: --key fehlt")
	}
	pk, err := ParsePublicKey(*keyText)
	if err != nil {
		return err
	}
	var data, sig []byte
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		f := fetcher{httpc: httpc}
		base := strings.TrimSuffix(src, "/") + "/"
		if data, err = f.download(base+indexFile, MaxIndexSize); err != nil {
			return err
		}
		if sig, err = f.download(base+sigFile, 1<<10); err != nil {
			return err
		}
	} else {
		if data, err = readLimited(filepath.Join(src, indexFile), MaxIndexSize); err != nil {
			return err
		}
		if sig, err = readLimited(filepath.Join(src, sigFile), 1<<10); err != nil {
			return err
		}
	}
	idx, err := VerifyIndex(pk, data, string(sig))
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "OK: Seriennummer %d, %d Pakete\n", idx.Serial, len(idx.Packages))
	return nil
}
