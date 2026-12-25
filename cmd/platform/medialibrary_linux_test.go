package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// MLB-1, REF-5 via the signed-in tenant gateway. The valid payload also
// exceeds 16 KiB, so widening the wrong endpoint cannot pass this test.
func testMediaLibrary(t *testing.T, f coreFixture) {
	const base = "admin/media-library"
	post := func(v any) string { buf, err := json.Marshal(v); coreCheck(t, err); return string(buf) }
	wave := mediaFixtureWAV()
	body := post(map[string]any{"name": "Confirmation", "audio": wave})
	f.call(f.member, base+"/upload", body, 403, nil)
	f.call(f.admin, base+"/remove", body, 413, nil)
	f.call(f.admin, base+"/upload", post(map[string]any{"name": "Invalid", "audio": wave[:44]}), 422, nil)
	var asset mediaAsset
	f.call(f.admin, base+"/upload", body, 200, &asset)
	if asset.Version != 1 || len(asset.Digest) != 64 || asset.Size != len(wave) {
		t.Fatal("invalid metadata")
	}
	var replay mediaAsset
	f.call(f.admin, base+"/upload", body, 200, &replay)
	if replay.ID != asset.ID {
		t.Fatal("lost acknowledgement duplicated upload")
	}
	var download mediaAsset
	f.call(f.admin, base+"/"+asset.ID, "", 200, &download)
	if !bytes.Equal(download.Audio, wave) || download.Digest != asset.Digest {
		t.Fatal("invalid audio retrieval")
	}
	f.call(f.foreign, base+"/"+asset.ID, "", 404, nil)
	var list struct{ Assets []mediaAsset }
	f.call(f.foreign, base, "", 200, &list)
	if len(list.Assets) != 0 {
		t.Fatal("foreign asset visible")
	}
	f.call(f.admin, base, "", 200, &list)
	if len(list.Assets) != 1 || list.Assets[0].Audio != nil {
		t.Fatal("catalogue leaked content")
	}
	change := func(v int64, on bool) string {
		return post(map[string]any{"id": asset.ID, "version": v, "slot": "callback.confirmed", "assigned": on})
	}
	remove := func(v int64) string { return post(map[string]any{"id": asset.ID, "version": v}) }
	f.call(f.foreign, base+"/assign", change(1, true), 404, nil)
	f.call(f.foreign, base+"/remove", remove(1), 404, nil)
	var linked mediaAsset
	f.call(f.admin, base+"/assign", change(1, true), 200, &linked)
	if linked.Version != 2 || len(linked.Uses) != 1 {
		t.Fatal("missing reference")
	}
	f.call(f.admin, base+"/remove", remove(2), 409, nil)
	f.call(f.admin, base+"/assign", change(1, false), 409, nil)
	f.call(f.admin, base+"/assign", change(2, false), 200, nil)
	// A pending prompt reference must also block retirement. Confirm the API
	// actually reaches the row lock before allowing this transaction to commit.
	tx, err := f.db.BeginTx(t.Context(), nil)
	coreCheck(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(t.Context(), `INSERT INTO v2_media_library.prompts(tenant_id,slot,asset_id)
	VALUES($1,'callback.confirmed',$2)`, f.tenant, asset.ID)
	coreCheck(t, err)
	committed := make(chan error, 1)
	go func() {
		until := time.Now().Add(time.Second)
		for time.Now().Before(until) {
			var blocked bool
			if err := tx.QueryRowContext(t.Context(), `SELECT EXISTS(SELECT FROM pg_locks WHERE NOT granted AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked); err != nil {
				_ = tx.Rollback()
				committed <- err
				return
			}
			if blocked {
				committed <- tx.Commit()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		_ = tx.Rollback()
		committed <- errors.New("retirement did not wait for the new reference")
	}()
	f.call(f.admin, base+"/remove", remove(3), 409, nil)
	coreCheck(t, <-committed)
	f.call(f.admin, base+"/assign", change(3, false), 200, nil)
	f.call(f.admin, base+"/remove", remove(4), 200, nil)
	f.call(f.admin, base+"/"+asset.ID, "", 404, nil)
	t.Log("MLB-1, REF-5 upload, replay, retrieval, isolation and retirement passed")
}
