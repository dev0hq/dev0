package app

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/plugins"
	"github.com/dev0hq/dev0/internal/store"
)

var _ Starter = (*PluginsModule)(nil)

// RegistryBookmark stores a user-saved plugin/pack registry index URL.
type RegistryBookmark struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	PublicKey string `json:"publicKey,omitempty"`
	Official  bool   `json:"official,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

// Start launches approved plugins whose opt-in autoStart flag is enabled, strictly re-verifying
// SHA-256 digest and capability approval before executing any binary (fail-closed on drift/tamper).
func (m *PluginsModule) Start(ctx context.Context) {
	deps, sup, err := m.state()
	if err != nil || sup == nil || deps.DB == nil {
		return
	}
	discovered, err := plugins.DiscoverPlugins(deps.Paths.BaseDir)
	if err != nil {
		if deps.Log != nil {
			deps.Log("plugins", "warn", fmt.Sprintf("auto-start scan failed: %v", err))
		}
		return
	}
	approvals, err := loadPluginApprovals(deps.DB)
	if err != nil {
		if deps.Log != nil {
			deps.Log("plugins", "warn", fmt.Sprintf("auto-start approvals load failed: %v", err))
		}
		return
	}
	runCtx := nonNilContext(ctx)
	for _, p := range discovered {
		app, ok := approvals[p.Manifest.ID]
		if !ok || !app.AutoStart {
			continue
		}
		if err := checkPluginApproved(deps.DB, p); err != nil {
			if deps.Log != nil {
				deps.Log("plugins", "warn", fmt.Sprintf("refused auto-start for %s: %v", p.Manifest.ID, err))
			}
			continue
		}
		st, err := sup.Start(runCtx, p)
		if err != nil {
			if deps.Log != nil {
				deps.Log("plugins", "warn", fmt.Sprintf("auto-start plugin %s failed: %v", p.Manifest.ID, err))
			}
			continue
		}
		if deps.Log != nil {
			deps.Log("plugins", "ok", fmt.Sprintf("auto-started plugin %s (pid %d)", st.ID, st.PID))
		}
		m.pushContextAsync(deps, sup, p)
	}
}

// UninstallPlugin stops the plugin process if running, removes its approval, and deletes its
// contained directory under plugins.d/ with symlink-safe checks.
func (api *PluginsAPI) UninstallPlugin(id string) error {
	deps, sup, err := api.m.state()
	if err != nil {
		return err
	}
	cleanID := strings.TrimSpace(id)
	if err := plugins.ValidateID(cleanID); err != nil {
		return err
	}
	if sup != nil {
		_ = sup.Stop(cleanID)
	}
	if err := plugins.UninstallPlugin(deps.Paths.BaseDir, cleanID); err != nil {
		return err
	}
	if deps.DB != nil && deps.DB.SQL() != nil {
		_, _ = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM plugin_approvals WHERE id = ?`, cleanID)
	}
	if deps.Log != nil {
		deps.Log("plugins", "ok", fmt.Sprintf("uninstalled plugin %s", cleanID))
	}
	if deps.OnMCPToolsChanged != nil {
		deps.OnMCPToolsChanged()
	}
	return nil
}

// UninstallPack deletes a declarative JSON pack under packs.d/ with symlink-safe checks.
func (api *PluginsAPI) UninstallPack(id string) error {
	deps, _, err := api.m.state()
	if err != nil {
		return err
	}
	cleanID := strings.TrimSpace(id)
	if err := plugins.ValidateID(cleanID); err != nil {
		return err
	}
	if err := plugins.UninstallPack(deps.Paths.BaseDir, cleanID); err != nil {
		return err
	}
	if deps.Log != nil {
		deps.Log("plugins", "ok", fmt.Sprintf("uninstalled pack %s", cleanID))
	}
	if packRes, perr := plugins.LoadPacksDetailed(deps.Paths.BaseDir); perr == nil {
		notifyPacksReloaded(deps, packRes)
	}
	if deps.OnMCPToolsChanged != nil {
		deps.OnMCPToolsChanged()
	}
	return nil
}

// SetPluginAutoStart toggles opt-in SHA-verified auto-start for an approved plugin.
func (api *PluginsAPI) SetPluginAutoStart(id string, enabled bool) error {
	deps, _, err := api.m.state()
	if err != nil {
		return err
	}
	cleanID := strings.TrimSpace(id)
	if err := plugins.ValidateID(cleanID); err != nil {
		return err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return fmt.Errorf("plugin database is unavailable")
	}
	if enabled {
		p, err := findDiscoveredPlugin(deps.Paths.BaseDir, cleanID)
		if err != nil {
			return err
		}
		if err := checkPluginApproved(deps.DB, p); err != nil {
			return fmt.Errorf("cannot enable auto-start for %s: %w", cleanID, err)
		}
	}
	val := 0
	if enabled {
		val = 1
	}
	res, err := deps.DB.SQL().ExecContext(context.Background(), `UPDATE plugin_approvals SET auto_start = ? WHERE id = ?`, val, cleanID)
	if err != nil {
		return fmt.Errorf("update plugin auto-start: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 && enabled {
		return fmt.Errorf("%w: %s", ErrPluginNotApproved, cleanID)
	}
	if deps.Log != nil {
		deps.Log("plugins", "ok", fmt.Sprintf("set auto-start=%v for plugin %s", enabled, cleanID))
	}
	return nil
}

type sqliteRegistryPinStore struct {
	db *store.DB
}

func (s sqliteRegistryPinStore) LookupPin(registryID string) (ed25519.PublicKey, bool, error) {
	if s.db == nil || s.db.SQL() == nil {
		return nil, false, nil
	}
	var raw string
	err := s.db.SQL().QueryRowContext(context.Background(),
		`SELECT COALESCE(public_key, '') FROM plugin_registry_bookmarks WHERE url = ?`,
		strings.TrimSpace(registryID),
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false, nil
	}
	pub, err := plugins.ParseEd25519PublicKey(raw)
	if err != nil {
		return nil, false, err
	}
	return pub, true, nil
}

func (s sqliteRegistryPinStore) SavePin(registryID string, pub ed25519.PublicKey) error {
	if s.db == nil || s.db.SQL() == nil {
		return fmt.Errorf("plugin database is unavailable")
	}
	cleanURL := strings.TrimSpace(registryID)
	pubHex := hex.EncodeToString(pub)
	res, err := s.db.SQL().ExecContext(context.Background(),
		`UPDATE plugin_registry_bookmarks SET public_key = ? WHERE url = ? AND (public_key IS NULL OR public_key = '')`,
		pubHex, cleanURL,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		id, idErr := store.NewSecretRef("reg")
		if idErr != nil {
			return idErr
		}
		name := deriveRegistryBookmarkName(cleanURL)
		now := time.Now().UTC().Format(time.RFC3339)
		if _, err := s.db.SQL().ExecContext(context.Background(),
			`INSERT INTO plugin_registry_bookmarks (id, name, url, public_key, created_at) VALUES (?, ?, ?, ?, ?)
			 ON CONFLICT(url) DO UPDATE SET public_key = CASE WHEN plugin_registry_bookmarks.public_key = '' THEN excluded.public_key ELSE plugin_registry_bookmarks.public_key END`,
			id, name, cleanURL, pubHex, now,
		); err != nil {
			return err
		}
	}
	existing, ok, lerr := s.LookupPin(cleanURL)
	if lerr != nil {
		return lerr
	}
	if ok && subtle.ConstantTimeCompare(existing, pub) != 1 {
		return fmt.Errorf("%w: %s", plugins.ErrRegistryKeyMismatch, cleanURL)
	}
	return nil
}

func deriveRegistryBookmarkName(rawURL string) string {
	if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil {
		if host := strings.TrimSpace(u.Hostname()); host != "" {
			return host
		}
	}
	return "Custom registry"
}

func fetchRegistryEntries(ctx context.Context, deps Deps, indexURL, pinnedPublicKey string) ([]plugins.RegistryEntry, error) {
	cleanURL := strings.TrimSpace(indexURL)
	trimmedKey := strings.TrimSpace(pinnedPublicKey)
	if trimmedKey != "" {
		pub, err := plugins.ParseEd25519PublicKey(trimmedKey)
		if err != nil {
			return nil, err
		}
		return plugins.FetchSignedRegistryIndex(ctx, cleanURL, pub)
	}
	if cleanURL == plugins.OfficialRegistryURL && strings.TrimSpace(plugins.OfficialRegistryPublicKey) != "" {
		pub, err := plugins.ParseEd25519PublicKey(plugins.OfficialRegistryPublicKey)
		if err != nil {
			return nil, err
		}
		return plugins.FetchSignedRegistryIndex(ctx, cleanURL, pub)
	}
	if deps.DB != nil && deps.DB.SQL() != nil {
		entries, _, err := plugins.FetchRegistryIndexWithTOFU(ctx, cleanURL, sqliteRegistryPinStore{db: deps.DB})
		return entries, err
	}
	return plugins.FetchRegistryIndex(ctx, cleanURL)
}

// CheckRegistryUpdates fetches indexURL and diffs every entry against locally installed plugins and packs.
func (api *PluginsAPI) CheckRegistryUpdates(indexURL string) ([]plugins.RegistryEntryStatus, error) {
	return api.CheckSignedRegistryUpdates(indexURL, "")
}

// CheckSignedRegistryUpdates fetches indexURL, enforces fail-closed Ed25519 signature verification
// against pinnedPublicKey (if supplied), OfficialRegistryPublicKey (for the official registry), or
// the SQLite TOFU pin store (for dev and third-party registries), and diffs entries against local installs.
func (api *PluginsAPI) CheckSignedRegistryUpdates(indexURL, pinnedPublicKey string) ([]plugins.RegistryEntryStatus, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return nil, err
	}
	entries, err := fetchRegistryEntries(nonNilContext(deps.StopCtx), deps, indexURL, pinnedPublicKey)
	if err != nil {
		return nil, err
	}
	installedPlugins, err := plugins.DiscoverPlugins(deps.Paths.BaseDir)
	if err != nil {
		return nil, err
	}
	installedPacks, err := plugins.LoadPacks(deps.Paths.BaseDir)
	if err != nil {
		return nil, err
	}
	return plugins.DiffRegistryUpdates(entries, installedPlugins, installedPacks), nil
}

// UpdateFromRegistry stops any running plugin, revokes old approval (never auto-approves updates),
// verifies SHA-256, and replaces the local pack or plugin.
func (api *PluginsAPI) UpdateFromRegistry(entry plugins.RegistryEntry) (plugins.RegistryInstallResult, error) {
	deps, sup, err := api.m.state()
	if err != nil {
		return plugins.RegistryInstallResult{}, err
	}
	if entry.Kind == plugins.RegistryKindPlugin {
		if err := plugins.ValidateID(entry.ID); err != nil {
			return plugins.RegistryInstallResult{}, err
		}
		if sup != nil {
			_ = sup.Stop(entry.ID)
		}
		if deps.DB != nil && deps.DB.SQL() != nil {
			_, _ = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM plugin_approvals WHERE id = ?`, entry.ID)
		}
	}
	res, err := plugins.UpdateRegistryEntry(nonNilContext(deps.StopCtx), deps.Paths.BaseDir, entry)
	if err != nil {
		return plugins.RegistryInstallResult{}, err
	}
	if deps.Log != nil {
		deps.Log("plugins", "ok", fmt.Sprintf("updated %s %s to v%s (re-approval required)", res.Kind, res.ID, res.Version))
	}
	if res.Kind == plugins.RegistryKindPack {
		if packRes, perr := plugins.LoadPacksDetailed(deps.Paths.BaseDir); perr == nil {
			notifyPacksReloaded(deps, packRes)
		}
	}
	return res, nil
}

// OfficialRegistryPreset returns the built-in Official dev0 Registry preset metadata.
func (api *PluginsAPI) OfficialRegistryPreset() RegistryBookmark {
	return RegistryBookmark{
		ID:        "official-dev0",
		Name:      plugins.OfficialRegistryName,
		URL:       plugins.OfficialRegistryURL,
		PublicKey: plugins.OfficialRegistryPublicKey,
		Official:  true,
	}
}

// ListRegistryBookmarks returns saved registry index bookmarks from SQLite.
func (api *PluginsAPI) ListRegistryBookmarks() ([]RegistryBookmark, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return []RegistryBookmark{}, nil
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(), `SELECT id, name, url, COALESCE(public_key, ''), created_at FROM plugin_registry_bookmarks ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("list registry bookmarks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]RegistryBookmark, 0)
	for rows.Next() {
		var b RegistryBookmark
		if err := rows.Scan(&b.ID, &b.Name, &b.URL, &b.PublicKey, &b.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan registry bookmark: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// SaveRegistryBookmark validates rawURL and persists a named registry bookmark in SQLite,
// preserving any existing TOFU-pinned public_key for that URL.
func (api *PluginsAPI) SaveRegistryBookmark(name, rawURL string) (RegistryBookmark, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return RegistryBookmark{}, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return RegistryBookmark{}, fmt.Errorf("plugin database is unavailable")
	}
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return RegistryBookmark{}, fmt.Errorf("bookmark name is required")
	}
	cleanURL := strings.TrimSpace(rawURL)
	if _, err := plugins.ValidateRegistryURL(cleanURL); err != nil {
		return RegistryBookmark{}, err
	}
	id, err := store.NewSecretRef("reg")
	if err != nil {
		return RegistryBookmark{}, err
	}
	bm := RegistryBookmark{
		ID:        id,
		Name:      cleanName,
		URL:       cleanURL,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := deps.DB.SQL().QueryRowContext(context.Background(),
		`INSERT INTO plugin_registry_bookmarks (id, name, url, created_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(url) DO UPDATE SET name = excluded.name
		 RETURNING id, COALESCE(public_key, ''), created_at`,
		bm.ID, bm.Name, bm.URL, bm.CreatedAt,
	).Scan(&bm.ID, &bm.PublicKey, &bm.CreatedAt); err != nil {
		return RegistryBookmark{}, fmt.Errorf("save registry bookmark: %w", err)
	}
	return bm, nil
}

// DeleteRegistryBookmark removes a saved registry bookmark by ID.
func (api *PluginsAPI) DeleteRegistryBookmark(id string) error {
	deps, _, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return fmt.Errorf("plugin database is unavailable")
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM plugin_registry_bookmarks WHERE id = ?`, strings.TrimSpace(id))
	return err
}

// VerifiedRegistryCheckRequest configures fail-closed Ed25519, Cosign, or TOFU registry verification.
type VerifiedRegistryCheckRequest struct {
	IndexURL           string `json:"indexUrl"`
	Mode               string `json:"mode,omitempty"` // any | ed25519 | cosign
	PinnedEd25519Key   string `json:"pinnedEd25519Key,omitempty"`
	CosignBundleJSON   string `json:"cosignBundleJson,omitempty"`
	CosignBundleURL    string `json:"cosignBundleUrl,omitempty"`
	CosignPublicKeyPEM string `json:"cosignPublicKeyPem,omitempty"`
}

// RegistryTrustSummary summarizes how a registry index passed fail-closed cryptographic verification.
type RegistryTrustSummary struct {
	Mode             string `json:"mode"` // ed25519-pinned | ed25519-official | ed25519-tofu | cosign
	KeyFingerprint   string `json:"keyFingerprint,omitempty"`
	TOFUFirstSeen    bool   `json:"tofuFirstSeen,omitempty"`
	CosignRekorIndex int64  `json:"cosignRekorIndex,omitempty"`
	VerifiedAt       string `json:"verifiedAt"`
}

// VerifiedRegistryUpdatesResult pairs cryptographic trust metadata with diffed registry entries.
type VerifiedRegistryUpdatesResult struct {
	Trust   RegistryTrustSummary          `json:"trust"`
	Entries []plugins.RegistryEntryStatus `json:"entries"`
}

func keyFingerprintSHA256(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:8])
}

func cosignPEMFingerprint(pemStr string) string {
	block, _ := pem.Decode([]byte(strings.TrimSpace(pemStr)))
	if block == nil {
		return ""
	}
	return keyFingerprintSHA256(block.Bytes)
}

func verifyRegistryBytesWithTrust(
	ctx context.Context,
	deps Deps,
	cleanURL string,
	raw []byte,
	req VerifiedRegistryCheckRequest,
) (RegistryTrustSummary, error) {
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = plugins.FeedSignatureModeAnySigned
	}
	switch mode {
	case plugins.FeedSignatureModeAnySigned, plugins.FeedSignatureModeEd25519, plugins.FeedSignatureModeCosign:
	default:
		return RegistryTrustSummary{}, fmt.Errorf("unsupported registry signature mode %q (expected any, ed25519, or cosign)", req.Mode)
	}

	var edPub []byte
	trimmedEd := strings.TrimSpace(req.PinnedEd25519Key)
	if trimmedEd != "" {
		pub, err := plugins.ParseEd25519PublicKey(trimmedEd)
		if err != nil {
			return RegistryTrustSummary{}, err
		}
		edPub = pub
	}

	var cosignBundle []byte
	if bJSON := strings.TrimSpace(req.CosignBundleJSON); bJSON != "" {
		cosignBundle = []byte(bJSON)
	} else if bURL := strings.TrimSpace(req.CosignBundleURL); bURL != "" {
		fetched, err := plugins.FetchRegistryIndexBytes(ctx, bURL)
		if err != nil {
			return RegistryTrustSummary{}, fmt.Errorf("fetch cosign bundle: %w", err)
		}
		cosignBundle = fetched
	}
	cosignPEM := strings.TrimSpace(req.CosignPublicKeyPEM)

	verifiedAt := time.Now().UTC().Format(time.RFC3339)

	// 1. Explicit Cosign mode.
	if mode == plugins.FeedSignatureModeCosign {
		if err := plugins.VerifyRegistryFeedMandatory(raw, plugins.FeedSignatureModeCosign, nil, cosignBundle, []byte(cosignPEM)); err != nil {
			return RegistryTrustSummary{}, err
		}
		return RegistryTrustSummary{
			Mode:             "cosign",
			KeyFingerprint:   cosignPEMFingerprint(cosignPEM),
			CosignRekorIndex: plugins.ParseCosignRekorIndex(cosignBundle),
			VerifiedAt:       verifiedAt,
		}, nil
	}

	// 2. Explicit Ed25519 pinned key (takes precedence in ed25519/any modes).
	if len(edPub) > 0 {
		if err := plugins.VerifyRegistryFeedMandatory(raw, plugins.FeedSignatureModeEd25519, edPub, nil, nil); err != nil {
			return RegistryTrustSummary{}, err
		}
		return RegistryTrustSummary{
			Mode:           "ed25519-pinned",
			KeyFingerprint: keyFingerprintSHA256(edPub),
			VerifiedAt:     verifiedAt,
		}, nil
	}

	// 3. In "any" mode, honor Cosign if explicitly supplied.
	if mode == plugins.FeedSignatureModeAnySigned && len(cosignBundle) > 0 && cosignPEM != "" {
		if err := plugins.VerifyRegistryFeedMandatory(raw, plugins.FeedSignatureModeCosign, nil, cosignBundle, []byte(cosignPEM)); err != nil {
			return RegistryTrustSummary{}, err
		}
		return RegistryTrustSummary{
			Mode:             "cosign",
			KeyFingerprint:   cosignPEMFingerprint(cosignPEM),
			CosignRekorIndex: plugins.ParseCosignRekorIndex(cosignBundle),
			VerifiedAt:       verifiedAt,
		}, nil
	}

	// 4. Official registry preset when configured with a pinned key.
	if cleanURL == plugins.OfficialRegistryURL && strings.TrimSpace(plugins.OfficialRegistryPublicKey) != "" {
		pub, err := plugins.ParseEd25519PublicKey(plugins.OfficialRegistryPublicKey)
		if err != nil {
			return RegistryTrustSummary{}, err
		}
		if err := plugins.VerifyRegistryFeedMandatory(raw, plugins.FeedSignatureModeEd25519, pub, nil, nil); err != nil {
			return RegistryTrustSummary{}, err
		}
		return RegistryTrustSummary{
			Mode:           "ed25519-official",
			KeyFingerprint: keyFingerprintSHA256(pub),
			VerifiedAt:     verifiedAt,
		}, nil
	}

	// 5. SQLite TOFU pin store fallback for Ed25519-signed feeds.
	if deps.DB != nil && deps.DB.SQL() != nil {
		pinStore := sqliteRegistryPinStore{db: deps.DB}
		_, hadPin, _ := pinStore.LookupPin(cleanURL)
		pub, err := plugins.VerifyOrPinRegistrySignature(raw, cleanURL, pinStore)
		if err != nil {
			return RegistryTrustSummary{}, err
		}
		return RegistryTrustSummary{
			Mode:           "ed25519-tofu",
			KeyFingerprint: keyFingerprintSHA256(pub),
			TOFUFirstSeen:  !hadPin,
			VerifiedAt:     verifiedAt,
		}, nil
	}

	return RegistryTrustSummary{}, fmt.Errorf("%w: no pinned Ed25519 key, Cosign bundle, or TOFU pin store available", plugins.ErrFeedUnsigned)
}

// CheckRegistryUpdatesVerified fetches indexUrl, enforces fail-closed Ed25519, Cosign, or TOFU
// verification, and returns trust metadata alongside diffed local pack/plugin statuses.
func (api *PluginsAPI) CheckRegistryUpdatesVerified(req VerifiedRegistryCheckRequest) (VerifiedRegistryUpdatesResult, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return VerifiedRegistryUpdatesResult{}, err
	}
	cleanURL := strings.TrimSpace(req.IndexURL)
	if _, err := plugins.ValidateRegistryURL(cleanURL); err != nil {
		return VerifiedRegistryUpdatesResult{}, err
	}
	ctx := nonNilContext(deps.StopCtx)
	raw, err := plugins.FetchRegistryIndexBytes(ctx, cleanURL)
	if err != nil {
		return VerifiedRegistryUpdatesResult{}, err
	}
	trust, err := verifyRegistryBytesWithTrust(ctx, deps, cleanURL, raw, req)
	if err != nil {
		return VerifiedRegistryUpdatesResult{}, err
	}
	entries, err := plugins.ParseVerifiedRegistryEntries(raw)
	if err != nil {
		return VerifiedRegistryUpdatesResult{}, err
	}
	installedPlugins, err := plugins.DiscoverPlugins(deps.Paths.BaseDir)
	if err != nil {
		return VerifiedRegistryUpdatesResult{}, err
	}
	installedPacks, err := plugins.LoadPacks(deps.Paths.BaseDir)
	if err != nil {
		return VerifiedRegistryUpdatesResult{}, err
	}
	return VerifiedRegistryUpdatesResult{
		Trust:   trust,
		Entries: plugins.DiffRegistryUpdates(entries, installedPlugins, installedPacks),
	}, nil
}

// ClearRegistryBookmarkPin clears the TOFU-pinned Ed25519 public key for a saved registry bookmark.
func (api *PluginsAPI) ClearRegistryBookmarkPin(id string) error {
	deps, _, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return fmt.Errorf("plugin database is unavailable")
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return fmt.Errorf("bookmark id is required")
	}
	res, err := deps.DB.SQL().ExecContext(context.Background(), `UPDATE plugin_registry_bookmarks SET public_key = '' WHERE id = ?`, cleanID)
	if err != nil {
		return fmt.Errorf("clear registry bookmark pin: %w", err)
	}
	if n, rErr := res.RowsAffected(); rErr == nil && n == 0 {
		return fmt.Errorf("registry bookmark %q not found", cleanID)
	}
	if deps.Log != nil {
		deps.Log("plugins", "ok", fmt.Sprintf("cleared TOFU key pin for registry bookmark %s", cleanID))
	}
	return nil
}

// PinRegistryBookmarkKey validates and pins an explicit Ed25519 public key on a saved registry bookmark.
func (api *PluginsAPI) PinRegistryBookmarkKey(id, pubkey string) (RegistryBookmark, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return RegistryBookmark{}, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return RegistryBookmark{}, fmt.Errorf("plugin database is unavailable")
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return RegistryBookmark{}, fmt.Errorf("bookmark id is required")
	}
	pub, err := plugins.ParseEd25519PublicKey(pubkey)
	if err != nil {
		return RegistryBookmark{}, err
	}
	pubHex := hex.EncodeToString(pub)
	var bm RegistryBookmark
	err = deps.DB.SQL().QueryRowContext(context.Background(),
		`UPDATE plugin_registry_bookmarks SET public_key = ? WHERE id = ?
		 RETURNING id, name, url, COALESCE(public_key, ''), created_at`,
		pubHex, cleanID,
	).Scan(&bm.ID, &bm.Name, &bm.URL, &bm.PublicKey, &bm.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return RegistryBookmark{}, fmt.Errorf("registry bookmark %q not found", cleanID)
	}
	if err != nil {
		return RegistryBookmark{}, fmt.Errorf("pin registry bookmark key: %w", err)
	}
	if deps.Log != nil {
		deps.Log("plugins", "ok", fmt.Sprintf("pinned Ed25519 key for registry bookmark %s", bm.Name))
	}
	return bm, nil
}
