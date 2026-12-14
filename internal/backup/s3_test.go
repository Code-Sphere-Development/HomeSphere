package backup

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeS3 is bucket "homes" with path-style requests.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	srv     *httptest.Server
	t       *testing.T
}

func newFakeS3(t *testing.T) *fakeS3 {
	f := &fakeS3{objects: map[string][]byte{"backups/other.txt": []byte("x")}, t: t}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKID/") || !strings.Contains(auth, "/eu-central-1/s3/aws4_request") ||
			r.Header.Get("X-Amz-Date") == "" || r.Header.Get("X-Amz-Content-Sha256") == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, "/homes/")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/homes/":
			prefix := r.URL.Query().Get("prefix")
			var keys []string
			for k := range f.objects {
				if strings.HasPrefix(k, prefix) {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			var b strings.Builder
			b.WriteString(`<?xml version="1.0"?><ListBucketResult>`)
			for _, k := range keys {
				fmt.Fprintf(&b, "<Contents><Key>%s</Key></Contents>", k)
			}
			b.WriteString(`</ListBucketResult>`)
			io.WriteString(w, b.String())
		case r.Method == http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			if int64(len(data)) != r.ContentLength || r.Header.Get("X-Amz-Content-Sha256") != "UNSIGNED-PAYLOAD" {
				f.t.Errorf("PUT %s: %d bytes, Content-Length %d", key, len(data), r.ContentLength)
			}
			f.objects[key] = data
		case r.Method == http.MethodDelete:
			delete(f.objects, key)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func TestBackupsToS3(t *testing.T) {
	f, _ := remoteFixture(t)
	s3 := newFakeS3(t)
	f.svc.remoteHTTP = s3.srv.Client()
	ctx := context.Background()
	secret := "SECRET"
	if _, err := f.svc.SetRemote(ctx, RemoteInput{Kind: "s3", URL: s3.srv.URL + "/", Username: "AKID", Password: &secret, Enabled: true}); err == nil {
		t.Fatal("S3 URL without bucket accepted")
	}
	v, err := f.svc.SetRemote(ctx, RemoteInput{Kind: "s3", Region: "eu-central-1", URL: s3.srv.URL + "/homes/backups", Username: "AKID", Password: &secret, Enabled: true})
	if err != nil || v.Kind != "s3" || v.Region != "eu-central-1" {
		t.Fatalf("set: %+v %v", v, err)
	}
	if err := f.svc.TestRemote(ctx); err != nil {
		t.Fatalf("test: %v", err)
	}
	if err := f.settings.Set(ctx, SettingKeep, 1); err != nil {
		t.Fatal(err)
	}
	var last Info
	for i := 0; i < 2; i++ {
		if last, err = f.svc.Create(ctx); err != nil {
			t.Fatal(err)
		}
		f.svc.remoteWG.Wait()
		f.clock.add(time.Hour)
	}
	s3.mu.Lock()
	keys := []string{}
	for k := range s3.objects {
		keys = append(keys, k)
	}
	enc := s3.objects["backups/"+last.Name+EncryptedSuffix]
	s3.mu.Unlock()
	sort.Strings(keys)
	if strings.Join(keys, ",") != "backups/other.txt,backups/"+last.Name+EncryptedSuffix {
		t.Fatalf("objects: %v", keys)
	}
	var plain bytes.Buffer
	key, _ := f.svc.cfg.SecretKey()
	if err := Decrypt(&plain, bytes.NewReader(enc), key); err != nil || !bytes.HasPrefix(gunzipBytes(t, plain.Bytes()), []byte("SQLite format 3")) {
		t.Fatalf("decrypt: %v", err)
	}
	if v, _ := f.svc.Remote(ctx); v.LastError != "" || v.LastFile != last.Name+EncryptedSuffix {
		t.Fatalf("status: %+v", v)
	}
}

func TestEncryptedSizeIsExact(t *testing.T) {
	key := bytes.Repeat([]byte{1}, 32)
	for _, n := range []int{0, 1, chunkSize, chunkSize + 1, 2 * chunkSize} {
		var b bytes.Buffer
		if err := Encrypt(&b, bytes.NewReader(make([]byte, n)), key); err != nil {
			t.Fatal(err)
		}
		if int64(b.Len()) != encryptedSize(int64(n)) {
			t.Errorf("size %d: encrypted %d, computed %d", n, b.Len(), encryptedSize(int64(n)))
		}
	}
}

// The "GET Bucket (List Objects)" example of AWS's Signature Version 4
// documentation (header-based auth for S3).
func TestSignS3MatchesAWSExample(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/?max-keys=2&prefix=J", nil)
	signS3(req, "AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "us-east-1", emptyHash,
		time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, " +
		"SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("Authorization\n got %s\nwant %s", got, want)
	}
}
