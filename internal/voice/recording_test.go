package voice

import (
	"bytes"
	"encoding/binary"
	rec "projectpoutinev2/internal/recordingevidence"
	"projectpoutinev2/internal/voicewire"
	"testing"
)

func TestRecordingNativeBoundary(t *testing.T) {
	id := func() string { return settlementUUID(t) }
	r := rec.NativeReport{Claim: voicewire.Claim{Version: voicewire.Version, Binding: id(), Observation: id(), Core: id()}, Caller: id(), Station: id(), Attempt: id(), State: "idle"}
	if !r.Valid() {
		t.Fatal("idle")
	}
	r.In = bytes.Repeat([]byte{0x80}, 1600)
	if r.Valid() {
		t.Fatal("audio on control")
	}
	r.Revision = 2
	r.State = "final"
	r.Out = bytes.Repeat([]byte{0xff}, 1600)
	if !r.Valid() {
		t.Fatal("valid recording")
	}
	wav := recordingWave(r.In, r.Out)
	if len(wav) != 3244 || string(wav[:4]) != "RIFF" || binary.LittleEndian.Uint16(wav[44:]) != 16062 {
		t.Fatal("mix")
	}
	if !bytes.Equal(recordingWave(r.Out, r.Out)[44:], make([]byte, 3200)) {
		t.Fatal("masked silence")
	}
	r.Out = r.Out[:800]
	if r.Valid() {
		t.Fatal("clock skew")
	}
	r.Out = r.In
	r.Station = r.Caller
	if r.Valid() {
		t.Fatal("identical legs")
	}
}
func TestRecordingSealScope(t *testing.T) {
	s := New(nil)
	if err := s.ConfigureVoicemail("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, s.voicemail.NonceSize())
	sum := []byte("digest")
	b := s.voicemail.Seal(nil, nonce, []byte("audio"), recordingAAD("tenant", "attempt", sum))
	for _, other := range [][]byte{recordingAAD("other", "attempt", sum), recordingAAD("tenant", "other", sum), voicemailAAD("tenant", "attempt", "", sum)} {
		if _, err := s.voicemail.Open(nil, nonce, b, other); err == nil {
			t.Fatal("scope confusion")
		}
	}
}
