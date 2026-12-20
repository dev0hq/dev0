package presetsinspect

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInspectorsRejectNonLoopback(t *testing.T) {
	if _, err := ListMinIOBuckets("https://s3.amazonaws.com", "a", "b"); err == nil {
		t.Fatalf("expected non-loopback MinIO rejected")
	}
	if _, err := ListMeilisearchIndexes("https://example.com", ""); err == nil {
		t.Fatalf("expected non-loopback Meilisearch rejected")
	}
}

func TestInspectorsLoopbackMockServers(t *testing.T) {
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
			t.Errorf("missing SigV4 header")
		}
		if r.URL.Path == "/" {
			_, _ = w.Write([]byte(`<ListAllMyBucketsResult><Buckets><Bucket><Name>uploads</Name><CreationDate>2026-01-01</CreationDate></Bucket></Buckets></ListAllMyBucketsResult>`))
			return
		}
		_, _ = w.Write([]byte(`<ListBucketResult><Contents><Key>a.png</Key><Size>123</Size><LastModified>2026-01-02</LastModified></Contents></ListBucketResult>`))
	}))
	defer s3.Close()

	buckets, err := ListMinIOBuckets(s3.URL, "minioadmin", "minioadmin")
	if err != nil || len(buckets) != 1 || buckets[0].Name != "uploads" {
		t.Fatalf("ListMinIOBuckets: %+v err=%v", buckets, err)
	}
	objs, err := ListMinIOObjects(s3.URL, "uploads", "", "minioadmin", "minioadmin")
	if err != nil || len(objs) != 1 || objs[0].Key != "a.png" {
		t.Fatalf("ListMinIOObjects: %+v err=%v", objs, err)
	}

	meili := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer devkey" {
			t.Errorf("missing bearer key")
		}
		if r.URL.Path == "/indexes" {
			_, _ = w.Write([]byte(`{"results":[{"uid":"posts","primaryKey":"id"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"hits":[{"id":1,"title":"hello"}],"estimatedTotalHits":1,"processingTimeMs":2}`))
	}))
	defer meili.Close()

	idxs, err := ListMeilisearchIndexes(meili.URL, "devkey")
	if err != nil || len(idxs) != 1 || idxs[0].UID != "posts" {
		t.Fatalf("ListMeilisearchIndexes: %+v err=%v", idxs, err)
	}
	res, err := SearchMeilisearchIndex(meili.URL, "posts", "hello", "devkey")
	if err != nil || len(res.Hits) != 1 || res.EstimatedTotalHits != 1 {
		t.Fatalf("SearchMeilisearchIndex: %+v err=%v", res, err)
	}
}
