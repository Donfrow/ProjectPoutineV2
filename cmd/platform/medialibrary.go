package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

const mediaLibraryCheck = `
 has_schema_privilege('v2_media_library','USAGE')
 AND NOT has_schema_privilege('v2_media_library','CREATE')
 AND has_function_privilege('v2_identity.routing_active()','EXECUTE')
 AND NOT has_function_privilege('v2_media_library.purge(uuid)','EXECUTE')
 AND (SELECT count(*) FROM pg_class c JOIN pg_policy p ON p.polrelid=c.oid
     WHERE c.oid IN ('v2_media_library.assets'::regclass,'v2_media_library.prompts'::regclass)
       AND c.relowner='v2_schema_owner'::regrole AND c.relforcerowsecurity AND row_security_active(c.oid)
       AND p.polname='media_scope' AND p.polpermissive AND p.polcmd='*' AND r.oid=ANY(p.polroles)
       AND has_table_privilege(c.oid,'SELECT') AND has_table_privilege(c.oid,'DELETE')
       AND NOT has_table_privilege(c.oid,'TRUNCATE,TRIGGER'))=2
 AND has_table_privilege('v2_media_library.prompts','INSERT')
 AND NOT has_any_column_privilege('v2_media_library.prompts','UPDATE')
 AND has_column_privilege('v2_media_library.assets','version','UPDATE')
 AND NOT EXISTS (SELECT FROM pg_attribute a WHERE a.attrelid='v2_media_library.assets'::regclass
     AND a.attnum>0 AND NOT a.attisdropped AND
     ((a.attname<>'version' AND has_column_privilege(a.attrelid,a.attnum,'UPDATE'))
       OR has_column_privilege(a.attrelid,a.attnum,'INSERT')<>(a.attname IN ('tenant_id','name','audio'))))
 AND NOT EXISTS (SELECT FROM pg_class c JOIN pg_namespace n ON c.relnamespace=n.oid
    WHERE left(n.nspname,3)='v2_' AND n.nspname<>'v2_media_library' AND c.relkind IN ('r','p','v','m','f')
    AND (has_table_privilege(c.oid,'DELETE,TRUNCATE,TRIGGER') OR has_any_column_privilege(c.oid,'INSERT,UPDATE,REFERENCES,SELECT')))`

const (
	mediaAudioLimit = 1 << 20
	mediaAssetLimit = 100
)

var promptSlots = []string{"callback.ani_intro", "callback.confirm_options", "callback.enter_number", "callback.entered_intro", "callback.confirm_entered_options", "callback.confirmed", "callback.failed"}

// MLB-1/5. Accept telephony-ready WAVE_FORMAT_MULAW only. A canonical
// fmt chunk, optional fact and final data chunk leave no room for embedded
// playlists, private metadata or trailing payloads. No external decoder runs.
func validMediaWave(b []byte) bool {
	if len(b) < 46 || len(b) > mediaAudioLimit || string(b[:4]) != "RIFF" || string(b[8:16]) != "WAVEfmt " {
		return false
	}
	u32 := binary.LittleEndian.Uint32
	u16 := binary.LittleEndian.Uint16
	if int(u32(b[4:])) != len(b)-8 || u16(b[20:]) != 7 || u16(b[22:]) != 1 || u32(b[24:]) != 8000 || u32(b[28:]) != 8000 || u16(b[32:]) != 1 || u16(b[34:]) != 8 {
		return false
	}
	pos := 36
	switch u32(b[16:]) {
	case 16:
	case 18:
		if u16(b[36:]) != 0 {
			return false
		}
		pos += 2
	default:
		return false
	}
	fact := 0
	if string(b[pos:pos+4]) == "fact" {
		if len(b) < pos+20 || u32(b[pos+4:]) != 4 {
			return false
		}
		fact = int(u32(b[pos+8:]))
		if fact <= 0 {
			return false
		}
		pos += 12
	}
	if string(b[pos:pos+4]) != "data" {
		return false
	}
	n := int(u32(b[pos+4:]))
	return n > 0 && n <= mediaAudioLimit && pos+8+n+n%2 == len(b) && (fact == 0 || fact == n) && (n%2 == 0 || b[len(b)-1] == 0)
}

type mediaAsset struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Digest  string   `json:"sha256"`
	Size    int      `json:"size"`
	Version int64    `json:"version"`
	Uses    []string `json:"uses"`
	Audio   []byte   `json:"audio,omitempty"`
}

const mediaColumns = `SELECT a.id,a.name,a.digest,a.size,a.version,
 COALESCE((SELECT json_agg(p.slot ORDER BY p.slot) FROM v2_media_library.prompts p
           WHERE (p.tenant_id,p.asset_id)=(a.tenant_id,a.id)),'[]')
 FROM v2_media_library.assets a WHERE tenant_id=$1`

func listMedia(ctx context.Context, tx *sql.Tx, tenant string) ([]mediaAsset, error) {
	rows, err := tx.QueryContext(ctx, mediaColumns+" ORDER BY a.name,a.id", tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []mediaAsset{}
	for rows.Next() {
		var a mediaAsset
		var uses []byte
		if err = rows.Scan(&a.ID, &a.Name, &a.Digest, &a.Size, &a.Version, &uses); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(uses, &a.Uses); err != nil {
			return nil, err
		}
		items = append(items, a)
	}
	return items, rows.Err()
}

var errMediaUsed = errors.New("unassign this prompt before removing it")
var errMediaFull = errors.New("remove an unused prompt before uploading another")

// One tenant lock also serializes competing claims for the same prompt slot.
// The composite foreign key remains a second fence against broken references.
func mediaTransaction(ctx context.Context, db *sql.DB, tenant string, mutate bool, run func(*sql.Tx) (any, error)) (any, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: !mutate})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Match lifecycle_step's lock order. Concurrent suspension must either
	// observe the complete change or make the active check below refuse it.
	if mutate {
		if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended(($1::uuid)::text,963634))`, tenant); err != nil {
			return nil, err
		}
	}
	if _, err = tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true),pg_advisory_xact_lock(hashtextextended(($1::uuid)::text,486921))`, tenant); err != nil {
		return nil, err
	}
	var active bool
	if err = tx.QueryRowContext(ctx, "SELECT v2_identity.routing_active()").Scan(&active); err != nil {
		return nil, err
	}
	if !active {
		return nil, errAccess
	}
	value, err := run(tx)
	if err != nil {
		return nil, err
	}
	return value, tx.Commit()
}

func (app *application) mediaLibraryRoutes(bind coreBinder) {
	bind("media-library", "GET /api/admin/media-library", "admin", app.mediaLibrary)
	bind("media-library", "GET /api/admin/media-library/{id}", "admin", app.mediaLibrary)
	bind("media-library", "POST /api/admin/media-library/upload", "admin", app.mediaLibrary)
	bind("media-library", "POST /api/admin/media-library/assign", "admin", app.mediaLibrary)
	bind("media-library", "POST /api/admin/media-library/remove", "admin", app.mediaLibrary)
}

func (app *application) mediaLibrary(w http.ResponseWriter, r *http.Request, s identity.Session) {
	ctx := r.Context()
	var audio []byte
	var name, slot string
	var target struct {
		ID      string `json:"id"`
		Version int64  `json:"version"`
	}
	var assigned bool
	const root = "/api/admin/media-library"
	method := r.Method
	if r.URL.RawQuery != "" {
		writeError(w, errInput)
		return
	}
	switch {
	case method == http.MethodGet:
		target.ID = r.PathValue("id")
		if target.ID != "" && !ids(target.ID) {
			writeError(w, routing.ErrNotFound)
			return
		}
	case r.URL.Path == root+"/upload":
		var input struct {
			Name  string `json:"name"`
			Audio string `json:"audio"`
		}
		if !decodeBounded(w, r, &input, 2<<20) {
			return
		}
		name = strings.TrimSpace(input.Name)
		var err error
		audio, err = base64.StdEncoding.Strict().DecodeString(input.Audio)
		if err != nil || !validMediaWave(audio) || name == "" || strings.ContainsRune(name, utf8.RuneError) || strings.IndexFunc(name, unicode.IsControl) >= 0 || utf8.RuneCountInString(name) > 200 {
			write(w, 422, map[string]string{"error": "Supply a prompt name and mono 8 kHz µ-law WAV up to 1 MiB."})
			return
		}
	case r.URL.Path == root+"/assign":
		var input struct {
			ID       string `json:"id"`
			Version  int64  `json:"version"`
			Slot     string `json:"slot"`
			Assigned *bool  `json:"assigned"`
		}
		if !decode(w, r, &input) {
			return
		}
		if !slices.Contains(promptSlots, input.Slot) || input.Assigned == nil {
			writeError(w, errInput)
			return
		}
		target.ID, target.Version, slot, assigned = input.ID, input.Version, input.Slot, *input.Assigned
	case r.URL.Path == root+"/remove":
		if !decode(w, r, &target) {
			return
		}
	default:
		writeError(w, errInput)
		return
	}
	if method == http.MethodPost && audio == nil && (!ids(target.ID) || target.Version < 1) {
		writeError(w, errInput)
		return
	}
	result, err := mediaTransaction(ctx, app.coreDB, s.TenantID, method == http.MethodPost, func(tx *sql.Tx) (any, error) {
		// Read uses in a fresh statement after any in-flight FK writer has
		// committed. The lock also excludes another FK insert until commit.
		if method == http.MethodPost && target.ID != "" {
			if _, err := tx.ExecContext(ctx, `SELECT 1 FROM v2_media_library.assets WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, s.TenantID, target.ID); err != nil {
				return nil, err
			}
		}
		items, err := listMedia(ctx, tx, s.TenantID)
		if err != nil {
			return nil, err
		}
		if method == http.MethodGet && target.ID == "" {
			return map[string]any{"assets": items, "slots": promptSlots, "limit": mediaAssetLimit}, nil
		}
		if audio != nil {
			digest := sha256.Sum256(audio)
			for _, a := range items {
				if a.Name == name {
					if a.Digest != hex.EncodeToString(digest[:]) {
						return nil, routing.ErrConflict
					}
					return a, nil
				}
			}
			if len(items) >= mediaAssetLimit {
				return nil, errMediaFull
			}
			var a mediaAsset
			a.Uses = []string{}
			err = tx.QueryRowContext(ctx, `INSERT INTO v2_media_library.assets(tenant_id,name,audio) VALUES ($1,$2,$3)
    RETURNING id,name,digest,size,version`, s.TenantID, name, audio).Scan(&a.ID, &a.Name, &a.Digest, &a.Size, &a.Version)
			return a, err
		}
		index := slices.IndexFunc(items, func(a mediaAsset) bool { return a.ID == target.ID })
		if index < 0 {
			return nil, routing.ErrNotFound
		}
		a := items[index]
		if method == http.MethodGet {
			err = tx.QueryRowContext(ctx, "SELECT audio FROM v2_media_library.assets WHERE tenant_id=$1 AND id=$2", s.TenantID, a.ID).Scan(&a.Audio)
			return a, err
		}
		if a.Version != target.Version {
			return nil, routing.ErrConflict
		}
		if slot == "" {
			if len(a.Uses) > 0 {
				return nil, errMediaUsed
			}
			_, err = tx.ExecContext(ctx, "DELETE FROM v2_media_library.assets WHERE tenant_id=$1 AND id=$2", s.TenantID, a.ID)
			return map[string]bool{"removed": true}, err
		}
		for _, owner := range items {
			if slices.Contains(owner.Uses, slot) && owner.ID != a.ID {
				return nil, routing.ErrConflict
			}
		}
		if slices.Contains(a.Uses, slot) == assigned {
			return a, nil
		}
		if assigned {
			_, err = tx.ExecContext(ctx, "INSERT INTO v2_media_library.prompts(tenant_id,asset_id,slot) VALUES ($1,$2,$3)", s.TenantID, a.ID, slot)
			a.Uses = append(a.Uses, slot)
			slices.Sort(a.Uses)
		} else {
			_, err = tx.ExecContext(ctx, "DELETE FROM v2_media_library.prompts WHERE tenant_id=$1 AND asset_id=$2 AND slot=$3", s.TenantID, a.ID, slot)
			a.Uses = slices.DeleteFunc(a.Uses, func(v string) bool { return v == slot })
		}
		if err != nil {
			return nil, err
		}
		err = tx.QueryRowContext(ctx, "UPDATE v2_media_library.assets SET version=version+1 WHERE tenant_id=$1 AND id=$2 RETURNING version", s.TenantID, a.ID).Scan(&a.Version)
		return a, err
	})
	switch err {
	case nil:
		write(w, 200, result)
	case errMediaFull, errMediaUsed:
		write(w, 409, map[string]string{"error": err.Error()})
	default:
		writeError(w, err)
	}
}
