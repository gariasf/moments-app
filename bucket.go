package main

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A bucket is the share links' bucket at Cloudflare, reached over its S3 API
// by exact key. It never lists.
type bucket struct {
	endpoint, name, accessKeyID, secret, hostname string
}

// readBucket reads the bucket's credential from share.env in the app data
// folder data. It's nil when there's no such file: sharing isn't set up. The
// file holds one NAME=value a line, the value bare or in single or double
// quotes, names other than these five ignored:
//
//	SHARE_R2_ENDPOINT=https://<account id>.r2.cloudflarestorage.com
//	SHARE_BUCKET=<the bucket's name>
//	SHARE_R2_ACCESS_KEY_ID=<the credential's key>
//	SHARE_R2_SECRET_ACCESS_KEY=<the credential's secret>
//	SHARE_HOSTNAME=<the hostname share links are under>
//
// Neither the key nor the secret is logged or sent to the page, nor put in
// an error.
func readBucket(data string) (*bucket, error) {
	text, failure := os.ReadFile(filepath.Join(data, "share.env"))
	if errors.Is(failure, fs.ErrNotExist) {
		return nil, nil
	}
	if failure != nil {
		return nil, failure
	}
	values := map[string]string{}
	for line := range strings.Lines(string(text)) {
		name, value, _ := strings.Cut(line, "=")
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		values[strings.TrimSpace(name)] = value
	}
	var missing []string
	for _, name := range []string{"SHARE_R2_ENDPOINT", "SHARE_BUCKET", "SHARE_R2_ACCESS_KEY_ID", "SHARE_R2_SECRET_ACCESS_KEY", "SHARE_HOSTNAME"} {
		if values[name] == "" {
			missing = append(missing, name)
		}
	}
	if missing != nil {
		return nil, fmt.Errorf("share.env has no %s", strings.Join(missing, ", "))
	}
	return &bucket{
		endpoint:    strings.TrimRight(values["SHARE_R2_ENDPOINT"], "/"),
		name:        values["SHARE_BUCKET"],
		accessKeyID: values["SHARE_R2_ACCESS_KEY_ID"],
		secret:      values["SHARE_R2_SECRET_ACCESS_KEY"],
		hostname:    values["SHARE_HOSTNAME"],
	}, nil
}

// put stores sizeBytes from body as key, of the type contentType, in one
// request, telling sentBytes, when given, how many have gone so far.
func (shareBucket *bucket) put(callContext context.Context, key string, body io.Reader, sizeBytes int64, contentType string, sentBytes func(int64)) error {
	if sentBytes != nil {
		body = &countingReader{Reader: body, sentBytes: sentBytes}
	}
	response, failure := shareBucket.send(callContext, "PUT", key, body, sizeBytes, contentType)
	if failure != nil {
		return failure
	}
	return response.Body.Close()
}

// get reads the object key whole, failing with fs.ErrNotExist when there's none.
func (shareBucket *bucket) get(callContext context.Context, key string) ([]byte, error) {
	response, failure := shareBucket.send(callContext, "GET", key, nil, 0, "")
	if failure != nil {
		return nil, failure
	}
	defer response.Body.Close()
	return io.ReadAll(response.Body)
}

func (shareBucket *bucket) has(callContext context.Context, key string) (bool, error) {
	response, failure := shareBucket.send(callContext, "HEAD", key, nil, 0, "")
	if errors.Is(failure, fs.ErrNotExist) {
		return false, nil
	}
	if failure != nil {
		return false, failure
	}
	return true, response.Body.Close()
}

// remove removes the object key, if it's there.
func (shareBucket *bucket) remove(callContext context.Context, key string) error {
	response, failure := shareBucket.send(callContext, "DELETE", key, nil, 0, "")
	if failure != nil {
		return failure
	}
	return response.Body.Close()
}

func (shareBucket *bucket) send(callContext context.Context, method, key string, body io.Reader, sizeBytes int64, contentType string) (*http.Response, error) {
	request, failure := http.NewRequestWithContext(callContext, method, shareBucket.endpoint+"/"+shareBucket.name+"/"+key, body)
	if failure != nil {
		return nil, failure
	}
	request.ContentLength = sizeBytes
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	amzDate := time.Now().UTC().Format("20060102T150405Z")
	request.Header.Set("X-Amz-Date", amzDate)
	request.Header.Set("X-Amz-Content-Sha256", "UNSIGNED-PAYLOAD")
	signed := []string{"host", "x-amz-content-sha256", "x-amz-date"}
	request.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s/auto/s3/aws4_request, SignedHeaders=%s, Signature=%s",
		shareBucket.accessKeyID, amzDate[:8], strings.Join(signed, ";"), signature(request, signed, shareBucket.secret, "auto")))
	response, failure := http.DefaultClient.Do(request)
	if failure != nil {
		return nil, failure
	}
	if response.StatusCode/100 == 2 {
		return response, nil
	}
	response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%s isn't in the bucket: %w", key, fs.ErrNotExist)
	}
	return nil, fmt.Errorf("the bucket answered %s to %s %s", response.Status, method, key)
}

// signature signs request, which has no query, with AWS Signature Version 4
// for S3 in region, over the headers named in signedHeaders, lowercase and
// sorted, and the payload hash and time in its X-Amz-Content-Sha256 and
// X-Amz-Date.
func signature(request *http.Request, signedHeaders []string, secret, region string) string {
	amzDate := request.Header.Get("X-Amz-Date")
	if len(amzDate) < len("20060102") {
		return ""
	}
	var headers strings.Builder
	for _, name := range signedHeaders {
		value := strings.Join(request.Header.Values(name), ",")
		if name == "host" {
			value = cmp.Or(request.Host, request.URL.Host)
		}
		fmt.Fprintf(&headers, "%s:%s\n", name, strings.TrimSpace(value))
	}
	canonical := strings.Join([]string{
		request.Method,
		request.URL.EscapedPath(),
		"",
		headers.String(),
		strings.Join(signedHeaders, ";"),
		request.Header.Get("X-Amz-Content-Sha256"),
	}, "\n")
	day := amzDate[:8]
	scope := day + "/" + region + "/s3/aws4_request"
	canonicalHash := sha256.Sum256([]byte(canonical))
	signingKey := []byte("AWS4" + secret)
	for _, part := range []string{day, region, "s3", "aws4_request", "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(canonicalHash[:])} {
		mac := hmac.New(sha256.New, signingKey)
		mac.Write([]byte(part))
		signingKey = mac.Sum(nil)
	}
	return hex.EncodeToString(signingKey)
}

type countingReader struct {
	io.Reader
	totalBytes int64
	sentBytes  func(int64)
}

func (counting *countingReader) Read(buffer []byte) (int, error) {
	readBytes, failure := counting.Reader.Read(buffer)
	if readBytes > 0 {
		counting.totalBytes += int64(readBytes)
		counting.sentBytes(counting.totalBytes)
	}
	return readBytes, failure
}
