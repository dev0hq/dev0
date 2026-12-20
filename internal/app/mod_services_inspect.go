package app

import "github.com/dev0hq/dev0/internal/presetsinspect"

// InspectMinIOBuckets lists buckets from a loopback MinIO/S3 endpoint without persisting credentials.
func (api *ServicesAPI) InspectMinIOBuckets(endpoint, accessKey, secretKey string) ([]presetsinspect.S3Bucket, error) {
	if _, _, err := api.m.state(); err != nil {
		return nil, err
	}
	return presetsinspect.ListMinIOBuckets(endpoint, accessKey, secretKey)
}

// InspectMinIOObjects lists up to 200 objects inside a loopback MinIO/S3 bucket.
func (api *ServicesAPI) InspectMinIOObjects(endpoint, bucket, prefix, accessKey, secretKey string) ([]presetsinspect.S3Object, error) {
	if _, _, err := api.m.state(); err != nil {
		return nil, err
	}
	return presetsinspect.ListMinIOObjects(endpoint, bucket, prefix, accessKey, secretKey)
}

// InspectMeilisearchIndexes lists indexes from a loopback Meilisearch endpoint without persisting API keys.
func (api *ServicesAPI) InspectMeilisearchIndexes(endpoint, apiKey string) ([]presetsinspect.MeiliIndex, error) {
	if _, _, err := api.m.state(); err != nil {
		return nil, err
	}
	return presetsinspect.ListMeilisearchIndexes(endpoint, apiKey)
}

// SearchMeilisearchIndex searches a loopback Meilisearch index (max 50 hits).
func (api *ServicesAPI) SearchMeilisearchIndex(endpoint, indexUID, query, apiKey string) (presetsinspect.MeiliSearchResult, error) {
	if _, _, err := api.m.state(); err != nil {
		return presetsinspect.MeiliSearchResult{}, err
	}
	return presetsinspect.SearchMeilisearchIndex(endpoint, indexUID, query, apiKey)
}
