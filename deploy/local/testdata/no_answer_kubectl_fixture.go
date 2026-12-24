package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
)

func require(valid bool) {
	if !valid {
		os.Exit(3)
	}
}

func main() {
	a := os.Args[1:]
	require(len(a) == 20)
	require(strings.Join(a[2:10], " ") == "--context k3d-projectpoutine-v2-dev -n projectpoutine-v2 exec voice-qa-0123456789ab-callback -c "+a[9])
	require(a[0] == "--kubeconfig" && a[1] == os.Getenv("V2_QA_NO_ANSWER_KUBECONFIG"))
	require(strings.Join(a[10:14], " ") == "-- timeout --signal=TERM --kill-after=1s")
	role := strings.TrimPrefix(a[9], "station-no-answer-")
	command := "station-witness-no-answer-" + role
	uids := map[string]string{"station": "65554", "recipient": "65555", "apply": "65556"}
	uid, found := uids[role]
	require(found)
	if role == "apply" {
		command = "station-apply-no-answer"
	}
	require(strings.Join(a[15:19], " ") == "/bin/bash -o pipefail -ec")
	scriptArgs := strings.Split(a[19], " ")
	require(len(scriptArgs) == 7 && scriptArgs[0] == "source" && scriptArgs[1] == "<(printf" && scriptArgs[2] == "%s")
	script, err := base64.StdEncoding.DecodeString(scriptArgs[3])
	require(err == nil)
	scopeDigest := strings.Repeat(map[string]string{"station": "a", "recipient": "b", "apply": "c"}[role], 64)
	for _, fragment := range []string{
		`= "` + uid + `:65532"`, "test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token",
		"sha256sum /opt/freeswitch/bin/voicewatch", `= "` + strings.Repeat("d", 64) + `"`,
		"sha256sum /station-no-answer-scope/input/scope.json", `= "` + scopeDigest + `"`,
		"date +%s%3N", "exec /opt/freeswitch/bin/voicewatch " + command,
	} {
		require(strings.Contains(string(script), fragment))
	}
	if role == "apply" {
		fmt.Println(`{"outcome":"stored"}`)
		return
	}
	tuple := os.Getenv("V2_QA_NO_ANSWER_TUPLE") + " " + role
	fmt.Println("PHYSICAL_NO_ANSWER_WITNESS_READY " + tuple)
	fmt.Println("PHYSICAL_NO_ANSWER_WITNESS_COMMITTED " + tuple + " stored " + scopeDigest)
}
