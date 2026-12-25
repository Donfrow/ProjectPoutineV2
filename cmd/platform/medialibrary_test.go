package main

import (
	"encoding/binary"
	"testing"
)

func mediaFixtureWAV() []byte {
	// Synthetic silence with a mu-law format extension and sample count.
	b := make([]byte, 58+16384)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 18)
	binary.LittleEndian.PutUint16(b[20:], 7)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 8000)
	binary.LittleEndian.PutUint32(b[28:], 8000)
	b[32], b[34] = 1, 8
	copy(b[38:], "fact")
	binary.LittleEndian.PutUint32(b[42:], 4)
	binary.LittleEndian.PutUint32(b[46:], 16384)
	copy(b[50:], "data")
	binary.LittleEndian.PutUint32(b[54:], 16384)
	for i := 58; i < len(b); i++ {
		b[i] = 255
	}
	return b
}

func TestMediaLibraryWAV(t *testing.T) {
	wav := mediaFixtureWAV()
	if !validMediaWave(wav) {
		t.Fatal("valid mu-law WAV rejected")
	}
	for i := 0; i < 58; i++ {
		if validMediaWave(wav[:i]) {
			t.Fatal("accepted truncated header")
		}
		wav[i] ^= 0x80
		if validMediaWave(wav) {
			t.Fatalf("accepted invalid header byte %d", i)
		}
		wav[i] ^= 0x80
	}
	if validMediaWave(append(wav, 0)) || validMediaWave(wav[:len(wav)-1]) || validMediaWave(make([]byte, mediaAudioLimit+1)) {
		t.Fatal("invalid length")
	}
}
