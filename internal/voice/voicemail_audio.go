package voice

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"errors"

	"projectpoutinev2/internal/voicewire"
)

func (s *Store) ConfigureVoicemail(secret string) error {
	key, err := hex.DecodeString(secret)
	if err != nil || len(key) != 32 {
		return errors.New("invalid voicemail encryption key")
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	s.voicemail, err = cipher.NewGCM(block)
	return err
}

// voicemailWAV creates one canonical, bounded mono PCM16/8kHz file. The
// caller-supplied bytes have no headers, names or format metadata.
func voicemailWAV(raw []byte) ([]byte, bool) {
	if len(raw) < voicewire.MinVoicemailPCMU || len(raw) > voicewire.MaxVoicemailPCMU {
		return nil, false
	}
	const headerSize = 44
	payload := len(raw) * 2
	wav := make([]byte, headerSize+payload)
	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(len(wav)-8))
	copy(wav[8:16], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1)
	binary.LittleEndian.PutUint16(wav[22:24], 1)
	binary.LittleEndian.PutUint32(wav[24:28], 8000)
	binary.LittleEndian.PutUint32(wav[28:32], 16000)
	binary.LittleEndian.PutUint16(wav[32:34], 2)
	binary.LittleEndian.PutUint16(wav[34:36], 16)
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], uint32(payload))
	var audible int
	for i, sample := range raw {
		encoded := ^sample
		magnitude := ((int(encoded&15)<<3)+132)<<((encoded>>4)&7) - 132
		if magnitude >= 180 {
			audible++
		}
		decoded := int16(magnitude)
		if encoded&128 != 0 {
			decoded = -decoded
		}
		binary.LittleEndian.PutUint16(wav[headerSize+i*2:], uint16(decoded))
	}
	if audible < 800 {
		clear(wav)
		return nil, false
	}
	return wav, true
}

func voicemailAAD(tenant, call, operation string, digest []byte) []byte {
	return []byte("projectpoutine-v2:voicemail:pcm16-8khz-mono:v1:" + tenant + ":" + call + ":" + operation + ":" + hex.EncodeToString(digest))
}
