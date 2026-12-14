//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"testing"
	"time"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/wirejson"
)

func TestNativeCallbackStationParkRejectedRead(t *testing.T) {
	mode := os.Getenv("V2_VOICE_CALLBACK_PARK_PROBE")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var scope stationrelay.ParkReadScope
	switch mode {
	case "":
		t.Skip("requires the isolated Park checkpoint role probe")
	case "wrong-uid":
		if os.Geteuid() != 65532 || !wirejson.Decode([]byte(os.Getenv("V2_VOICE_CALLBACK_PARK_PROBE_SCOPE")), &scope) {
			t.Fatal("Park checkpoint wrong-UID probe lacks its fixture role or exact scope")
		}
		address := &net.UnixAddr{Name: "/station-park/control/station.sock", Net: "unixpacket"}
		conn, err := net.DialUnix("unixpacket", nil, address)
		if err != nil {
			t.Fatal("wrong-UID fixture could not connect to the actual Park socket:", err)
		}
		defer conn.Close()
		if err := conn.SetDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		request, err := json.Marshal(struct {
			Version int                        `json:"version"`
			Scope   stationrelay.ParkReadScope `json:"scope"`
		}{Version: 1, Scope: scope})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = conn.Write(request)
		_ = conn.CloseWrite()
		if n, err := conn.Read(make([]byte, 1024)); n != 0 || err == nil {
			t.Fatal("the connected wrong UID obtained a Park observation")
		}
	case "wrong-challenge":
		body, err := os.ReadFile("/station-park-witness/scope.json")
		if err != nil || os.Geteuid() != 65533 || !wirejson.Decode(body, &scope) {
			t.Fatal("Park checkpoint wrong-challenge probe lacks its fixture role or scope")
		}
		scope.Challenge = qaCallbackUUID(t)
		got, err := stationrelay.ReadPark(ctx, scope)
		if err == nil || got != (stationrelay.ParkCheckpoint{}) {
			t.Fatal("the correct UID with a wrong challenge obtained a Park observation")
		}
	default:
		t.Fatal("unknown Park checkpoint negative probe")
	}
}
