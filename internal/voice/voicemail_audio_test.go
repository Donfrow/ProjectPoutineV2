package voice

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"strings"
	"testing"
)

func TestVoicemailCanonicalWaveAndSeal(t *testing.T) {
	if _, ok := voicemailWAV(bytes.Repeat([]byte{0xff}, 16000)); ok {
		t.Fatal("silent recording was accepted")
	}
	if _, ok := voicemailWAV(make([]byte, 24001)); ok {
		t.Fatal("oversized recording was accepted")
	}
	wav, ok := voicemailWAV(bytes.Repeat([]byte{0x8f, 0x0f}, 4000))
	if !ok || len(wav) != 16044 || string(wav[:4]) != "RIFF" || string(wav[8:16]) != "WAVEfmt " ||
		binary.LittleEndian.Uint16(wav[20:22]) != 1 || binary.LittleEndian.Uint16(wav[22:24]) != 1 ||
		binary.LittleEndian.Uint32(wav[24:28]) != 8000 || binary.LittleEndian.Uint32(wav[40:44]) != 16000 ||
		int16(binary.LittleEndian.Uint16(wav[44:46])) <= 0 || int16(binary.LittleEndian.Uint16(wav[46:48])) >= 0 {
		t.Fatal("voicemail was not canonical mono PCM16 at 8 kHz")
	}
	store := New(nil)
	if err := store.ConfigureVoicemail(strings.Repeat("27", 32)); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(wav)
	nonce := bytes.Repeat([]byte{0x13}, store.voicemail.NonceSize())
	seal := store.voicemail.Seal(nil, nonce, wav, voicemailAAD("tenant", "call", "operation", digest[:]))
	if _, err := store.voicemail.Open(nil, nonce, seal, voicemailAAD("other", "call", "operation", digest[:])); err == nil {
		t.Fatal("another tenant opened the recording")
	}
	seal[len(seal)-1] ^= 0xff
	if _, err := store.voicemail.Open(nil, nonce, seal, voicemailAAD("tenant", "call", "operation", digest[:])); err == nil {
		t.Fatal("modified recording passed authentication")
	}
}
