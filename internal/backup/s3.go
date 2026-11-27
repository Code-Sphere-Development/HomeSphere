package backup

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// S3 remote target: path-style URLs (https://endpoint/bucket/prefix/),
// requests signed with AWS Signature Version 4. The body of uploads is not
// hashed (UNSIGNED-PAYLOAD; the transport is TLS and the file is
// authenticated by its own encryption).

const s3Service = "s3"

// encryptedSize is the length Encrypt produces for size bytes of plaintext.
func encryptedSize(size int64) int64 {
	chunks := (size + chunkSize - 1) / chunkSize
	if chunks == 0 {
		chunks = 1
	}
	return int64(len(EncryptedMagic)) + saltSize + chunks*(4+chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead) + size
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// s3Escape escapes a path segment or query value as SigV4 wants (RFC 3986).
func s3Escape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// signS3 signs req (SigV4). payloadHash is the hex SHA-256 of the body or
// "UNSIGNED-PAYLOAD".
func signS3(req *http.Request, accessKey, secretKey, region, payloadHash string, now time.Time) {
	amzDate := now.UTC().Format("20060102T150405Z")
	day := amzDate[:8]
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	host := req.URL.Host
	// Canonical URI: every segment escaped once.
	segs := strings.Split(req.URL.Path, "/")
	for i, s := range segs {
		segs[i] = s3Escape(s)
	}
	canonURI := strings.Join(segs, "/")
	if canonURI == "" {
		canonURI = "/"
	}
	q := req.URL.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var qs []string
	for _, k := range keys {
		for _, v := range q[k] {
			qs = append(qs, s3Escape(k)+"="+s3Escape(v))
		}
	}
	signed := "host;x-amz-content-sha256;x-amz-date"
	canonHeaders := "host:" + host + "\nx-amz-content-sha256:" + payloadHash + "\nx-amz-date:" + amzDate + "\n"
	canon := strings.Join([]string{req.Method, canonURI, strings.Join(qs, "&"), canonHeaders, signed, payloadHash}, "\n")
	scope := day + "/" + region + "/" + s3Service + "/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + sha256Hex([]byte(canon))
	k := hmacSHA256([]byte("AWS4"+secretKey), day)
	k = hmacSHA256(k, region)
	k = hmacSHA256(k, s3Service)
	k = hmacSHA256(k, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(k, toSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+accessKey+"/"+scope+", SignedHeaders="+signed+", Signature="+sig)
}

// s3Parts splits a remote URL into the bucket base (scheme://host/bucket)
// and the key prefix ("prefix/" or "").
func s3Parts(raw string) (base, prefix string, err error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", err
	}
	p := strings.TrimPrefix(u.Path, "/")
	bucket, rest, _ := strings.Cut(p, "/")
	if bucket == "" {
		return "", "", fmt.Errorf("%w: the URL needs the bucket as first path segment", ErrRemoteInvalid)
	}
	return u.Scheme + "://" + u.Host + "/" + bucket, rest, nil
}

func (s *Service) s3Do(ctx context.Context, r remote, method, rawURL string, body io.Reader, size int64, payloadHash string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.ContentLength = size
	}
	req.Header.Set("User-Agent", "HomeSphere")
	signS3(req, r.username, r.password, r.region, payloadHash, s.cfg.Now())
	return s.remoteClient().Do(req)
}

var emptyHash = sha256Hex(nil)

// s3List returns the names of our encrypted backups under the prefix, sorted.
func (s *Service) s3List(ctx context.Context, r remote) ([]string, error) {
	base, prefix, err := s3Parts(r.url)
	if err != nil {
		return nil, err
	}
	q := url.Values{"list-type": {"2"}, "prefix": {prefix + "smarthome-"}}
	resp, err := s.s3Do(ctx, r, http.MethodGet, base+"/?"+q.Encode(), nil, 0, emptyHash)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, statusErr("S3 LIST", resp)
	}
	var res struct {
		Contents []struct {
			Key string `xml:"Key"`
		} `xml:"Contents"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, remoteMetaLimit)).Decode(&res); err != nil {
		return nil, fmt.Errorf("S3 LIST: unreadable answer: %w", err)
	}
	var out []string
	for _, c := range res.Contents {
		if name := strings.TrimPrefix(c.Key, prefix); remoteNameRE.MatchString(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (s *Service) s3Put(ctx context.Context, r remote, file, name string, key []byte) error {
	base, prefix, err := s3Parts(r.url)
	if err != nil {
		return err
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(Encrypt(pw, f, key)) }()
	defer pr.Close()
	resp, err := s.s3Do(ctx, r, http.MethodPut, base+"/"+prefix+name, pr, encryptedSize(fi.Size()), "UNSIGNED-PAYLOAD")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusErr("S3 PUT", resp)
	}
	return nil
}

func (s *Service) s3Delete(ctx context.Context, r remote, name string) error {
	base, prefix, err := s3Parts(r.url)
	if err != nil {
		return err
	}
	resp, err := s.s3Do(ctx, r, http.MethodDelete, base+"/"+prefix+name, nil, 0, emptyHash)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusNotFound {
		return statusErr("S3 DELETE", resp)
	}
	return nil
}
