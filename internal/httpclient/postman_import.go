package httpclient

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

type postmanV2Item struct {
	Name    string          `json:"name"`
	Item    []postmanV2Item `json:"item"`
	Request *struct {
		Method string `json:"method"`
		Header []struct {
			Key      string `json:"key"`
			Value    string `json:"value"`
			Disabled bool   `json:"disabled"`
		} `json:"header"`
		URL  json.RawMessage `json:"url"`
		Auth *struct {
			Type   string `json:"type"`
			Bearer []struct {
				Key   string `json:"key"`
				Value string `json:"value"`
			} `json:"bearer"`
			Basic []struct {
				Key   string `json:"key"`
				Value string `json:"value"`
			} `json:"basic"`
			APIKey []struct {
				Key   string `json:"key"`
				Value string `json:"value"`
			} `json:"apikey"`
		} `json:"auth"`
		Body *struct {
			Mode       string `json:"mode"`
			Raw        string `json:"raw"`
			URLEncoded []struct {
				Key      string `json:"key"`
				Value    string `json:"value"`
				Disabled bool   `json:"disabled"`
			} `json:"urlencoded"`
			FormData []struct {
				Key      string `json:"key"`
				Value    string `json:"value"`
				Disabled bool   `json:"disabled"`
			} `json:"formdata"`
		} `json:"body"`
	} `json:"request"`
}

func parsePostmanV2Collection(raw string) (ImportedCollection, error) {
	var col struct {
		Info struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"info"`
		Variable []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		} `json:"variable"`
		Item []postmanV2Item `json:"item"`
	}
	if err := json.Unmarshal([]byte(raw), &col); err != nil {
		return ImportedCollection{}, fmt.Errorf("parse Postman v2.1 collection: %w", err)
	}
	vars := make(map[string]string)
	for _, v := range col.Variable {
		k := strings.TrimSpace(v.Key)
		if k != "" {
			vars[k] = v.Value
		}
	}
	reqs := make([]ImportedRequest, 0)
	var walk func(items []postmanV2Item, folder string)
	walk = func(items []postmanV2Item, folder string) {
		for _, it := range items {
			if len(reqs) >= maxImportedReqs {
				return
			}
			if len(it.Item) > 0 {
				next := strings.TrimSpace(it.Name)
				if folder != "" && next != "" {
					next = folder + "/" + next
				} else if folder != "" {
					next = folder
				}
				walk(it.Item, next)
				continue
			}
			if it.Request == nil {
				continue
			}
			rawURL := ""
			if len(it.Request.URL) > 0 {
				if err := json.Unmarshal(it.Request.URL, &rawURL); err != nil {
					var obj struct {
						Raw   string   `json:"raw"`
						Host  []string `json:"host"`
						Path  []string `json:"path"`
						Query []struct {
							Key      string `json:"key"`
							Value    string `json:"value"`
							Disabled bool   `json:"disabled"`
						} `json:"query"`
					}
					if json.Unmarshal(it.Request.URL, &obj) == nil {
						rawURL = strings.TrimSpace(obj.Raw)
						if rawURL == "" && len(obj.Host) > 0 {
							rawURL = "https://" + strings.Join(obj.Host, ".")
							if len(obj.Path) > 0 {
								rawURL += "/" + strings.Join(obj.Path, "/")
							}
							var qp []string
							for _, q := range obj.Query {
								if !q.Disabled && q.Key != "" {
									qp = append(qp, url.QueryEscape(q.Key)+"="+q.Value)
								}
							}
							if len(qp) > 0 {
								rawURL += "?" + strings.Join(qp, "&")
							}
						}
					}
				}
			}
			hdrs := make(map[string]string)
			for _, h := range it.Request.Header {
				if !h.Disabled && strings.TrimSpace(h.Key) != "" {
					hdrs[strings.TrimSpace(h.Key)] = h.Value
				}
			}
			req := Request{
				Method:  strings.ToUpper(strings.TrimSpace(it.Request.Method)),
				URL:     strings.TrimSpace(rawURL),
				Headers: hdrs,
			}
			if req.Method == "" {
				req.Method = "GET"
			}
			if it.Request.Auth != nil {
				switch strings.ToLower(it.Request.Auth.Type) {
				case "bearer":
					req.AuthType = "bearer"
					req.HasAuthSecret = true
				case "basic":
					req.AuthType = "basic"
					req.HasAuthSecret = true
				case "apikey":
					req.AuthType = "api-key"
					req.HasAuthSecret = true
					for _, kv := range it.Request.Auth.APIKey {
						if kv.Key == "key" && strings.TrimSpace(kv.Value) != "" {
							req.AuthHeader = strings.TrimSpace(kv.Value)
						}
					}
				}
			}
			if it.Request.Body != nil {
				switch strings.ToLower(it.Request.Body.Mode) {
				case "urlencoded":
					vals := url.Values{}
					for _, kv := range it.Request.Body.URLEncoded {
						if !kv.Disabled && kv.Key != "" {
							vals.Add(kv.Key, kv.Value)
						}
					}
					req.Body = vals.Encode()
					if req.Headers["Content-Type"] == "" {
						req.Headers["Content-Type"] = "application/x-www-form-urlencoded"
					}
				case "formdata":
					mp := make(map[string]string)
					for _, kv := range it.Request.Body.FormData {
						if !kv.Disabled && kv.Key != "" {
							mp[kv.Key] = kv.Value
						}
					}
					if len(mp) > 0 {
						req.Multipart = mp
					}
				default:
					req.Body = it.Request.Body.Raw
				}
			}
			reqs = append(reqs, ImportedRequest{
				Name:    strings.TrimSpace(it.Name),
				Folder:  folder,
				Request: req,
			})
		}
	}
	walk(col.Item, "")
	name := strings.TrimSpace(col.Info.Name)
	if name == "" {
		name = "Imported Postman Collection"
	}
	var outVars map[string]string
	if len(vars) > 0 {
		outVars = vars
	}
	return ImportedCollection{
		Name:        name,
		Description: strings.TrimSpace(col.Info.Description),
		Format:      "postman_v2",
		BaseURL:     vars["baseUrl"],
		Variables:   outVars,
		Requests:    reqs,
	}, nil
}
