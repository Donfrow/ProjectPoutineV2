package main

import "fmt"

type recoveryTarget struct {
	sealedPrePark            bool
	pins                     map[string]string
	planIssued, planDeadline string
	relaySize                int
	relayHash, readyHash     string
	terminalLeg              string
	terminalMicro            int64
	recipientLeg             string
	admitted                 bool
	bridgedFixture           bool
	reciprocalFixture        bool
	preparedCustody          bool
}

func (target recoveryTarget) nativeReceipt() string {
	if target.terminalLeg == "" {
		return "STATION_CLAIM_NATIVE_RETIRED"
	}
	if target.recipientLeg != "" {
		if target.preparedCustody {
			return fmt.Sprintf("STATION_CLAIM_NATIVE_RETIRED terminal %s %d prepared-recipient-absent %s", target.terminalLeg, target.terminalMicro, target.recipientLeg)
		}
		if target.bridgedFixture {
			return fmt.Sprintf("STATION_CLAIM_NATIVE_RETIRED terminal %s %d bridged-fixture-recipient-closed %s", target.terminalLeg, target.terminalMicro, target.recipientLeg)
		}
		if target.admitted {
			return fmt.Sprintf("STATION_CLAIM_NATIVE_RETIRED terminal %s %d admitted-recipient-closed %s", target.terminalLeg, target.terminalMicro, target.recipientLeg)
		}
		return fmt.Sprintf("STATION_CLAIM_NATIVE_RETIRED terminal %s %d recipient-absent %s", target.terminalLeg, target.terminalMicro, target.recipientLeg)
	}
	return fmt.Sprintf("STATION_CLAIM_NATIVE_RETIRED terminal %s %d", target.terminalLeg, target.terminalMicro)
}

func (target recoveryTarget) nativeCheckReceipt() string {
	receipt := fmt.Sprintf("STATION_CLAIM_NATIVE_TERMINAL_CHECKED %s %d", target.terminalLeg, target.terminalMicro)
	if target.recipientLeg != "" {
		if target.preparedCustody {
			receipt += " prepared-recipient-absent " + target.recipientLeg
		} else if target.bridgedFixture {
			receipt += " bridged-fixture-recipient-closed " + target.recipientLeg
		} else if target.admitted {
			receipt += " admitted-recipient-closed " + target.recipientLeg
		} else {
			receipt += " recipient-absent " + target.recipientLeg
		}
	}
	return receipt
}

var twelfthTarget = recoveryTarget{
	pins: map[string]string{
		"tenant": "c8c8aeac-9827-4370-82ad-925944d740a8", "attempt": "f1a4bef5-7576-4ba2-97f7-18d6c0eb27c4",
		"interaction": "110db11d-0695-49d0-981e-079a20be27a5", "generation": "14423cdf-2ce9-4613-acca-9d31f127902d",
		"runtime": "8e01c5b2-db34-4228-98b7-275f8c3586d4", "core": "2c35d348-ff45-4e02-bf3f-c5cfc264c795",
		"boot": "daf60e71-6791-4034-af3f-54d0454417cd", "observation": "db5a0475-0b8c-4902-b45c-a8e648cfd0b2",
		"voicePod": "e6806498-2b3a-4649-a64c-293671f0a9e7", "binding": "9d6948cc-99c5-4593-ac22-35a9ba051150",
		"queue": "28fcc411-124f-4543-960d-7c0b75b5051f", "agent": "16a63ceb-1fd4-4384-a508-269dcc485ac8",
		"reserveRequest": "0fdf7a5e-708c-462d-a87e-feffebb1b574", "browserRequest": "d1018bbf-8042-4abc-8cae-e37b472764cc",
		"tokenDigest": "c694d3726f5cae2671208644a564d541bda6e30936a958b30b03cda94d686294",
		"planDigest":  "1aa17a3a8ae2def4a107a28ddcf3daa306ad2e260508330e97d8cd55e27b6964",
		"checkoutAt":  "2026-12-13 23:44:28.134002+00", "leaseDigest": "22afa56c68025571617d7030356b4f7ef50a1b6463af7e62581c22d13f450982",
		"answerAt": "2026-12-13 23:44:28.52214+00", "answerDigest": "a299389975fb7872952c2110be6a9c8d3d75a370317af1dd3cf499d1e229b4a6",
		"readyAt": "2026-12-13 23:44:29.155453+00", "readyUntil": "2026-12-13 23:44:34.155453+00",
		"claimProof": "2f0704e0fc7ebf0b2ff5afcd230f1768093a4e094fb4992b54c19df8df063985",
		"issuedAt":   "2026-12-13 23:44:29.552135+00", "deadline": "2026-12-13 23:44:41.239008+00",
		"challenge": "faacef7c-df21-433e-b6e5-14a4ed0633eb", "recipient": "8cdaa874-90c6-4071-bd34-a600dcfd4ae5",
		"preparationRequest": "a2c0c34a-4098-4eb3-9d03-b868943f93a6", "preparationAt": "2026-12-13 23:44:26.416234+00",
		"custodyDigest": "db146b8791896d07f0313d6467f2c2990877622fab4798715ee959121fabed2d",
	},
	planIssued: "2026-12-13T23:44:29.552135Z", planDeadline: "2026-12-13T23:44:41.239008Z", relaySize: 482,
	relayHash:   "600a79e61adc6004764a70337ea8b93d9caa7cd027e3ea65c5b7be70b2b31db9",
	readyHash:   "284265fb8b53e34048e79951b6f2c05e2c1aa7c34b8e9f136e5ed5a81fe67f81",
	terminalLeg: "50f7cb92-7818-41c9-9448-e77152fa337e", terminalMicro: 1797205470846845,
	recipientLeg: "8cdaa874-90c6-4071-bd34-a600dcfd4ae5",
}

var seventhTarget = recoveryTarget{
	pins: map[string]string{
		"tenant": "a6506e23-9ce8-4842-aa44-740ebe9198f4", "attempt": "6cf8d115-df62-4a89-9657-df1a4e19d7b1",
		"interaction": "3075477f-b797-486f-b04e-ca7369b33bb0", "generation": "dc0760fc-c23b-4a25-9edb-20f362dda9d8",
		"runtime": "8e01c5b2-db34-4228-98b7-275f8c3586d4", "core": "70836e1c-c459-4711-9573-ea44e10ebf4b",
		"boot": "714175fe-4809-4588-9af6-f9352bb2d033", "observation": "b5c52831-fd27-4719-a2d9-959079d9a5c2",
		"voicePod": "ced81145-4674-4c48-854e-1856505a0e56", "binding": "0e50babf-6c09-44fb-8ee0-8df68ccb1857",
		"queue": "87155bf2-d923-4b5a-9714-f81d69123b1a", "agent": "6bf9965d-f4c3-4ddd-9ba3-ecac45ea871e",
		"reserveRequest": "64c8eaf4-b425-4ef4-a852-c2c586a0697c", "browserRequest": "f0678e2c-ce0a-414e-b6d0-7f30c5447af7",
		"tokenDigest": "926b366c2ebb4b4035282dfb3378cc6fa4063bab2aa046f90717ac4584c9ab4c",
		"planDigest":  "2a8b1cd0345a9014b1a9324e770bcdffd88b3d3258301e754ff73e9f9f23722a",
		"checkoutAt":  "2026-12-13 21:47:37.72672+00", "leaseDigest": "cbfe27a262acb06de3382e26bd77c277370527231d87e3be1d8b0323a4b3b4fc",
		"answerAt": "2026-12-13 21:47:38.156255+00", "answerDigest": "fbb712fd54cd85932046454a562e77721035ccbab5aed33287910778081989c7",
		"readyAt": "2026-12-13 21:47:38.651996+00", "readyUntil": "2026-12-13 21:47:43.651996+00",
		"claimProof": "12def5a5f7336d87f50b5fafc0db03ce6517163f590b443b52ff9d7d6a22f4a0",
		"issuedAt":   "2026-12-13 21:47:39.25135+00", "deadline": "2026-12-13 21:47:48.388993+00",
		"challenge": "283071c4-4fc4-4fa9-a929-eb3ce1001b35", "recipient": "b8ec810b-e24a-4bea-b9f8-eaa39a8fab2e",
		"preparationRequest": "1990c1a5-3426-4b82-8f09-ebc94d0748e5", "preparationAt": "2026-12-13 21:47:35.801005+00",
		"custodyDigest": "f332ad4ff0ea86221b07cb12e18c0777516cf7925f8a01c4d652eeb5a1a1027d",
	},
	planIssued: "2026-12-13T21:47:39.25135Z", planDeadline: "2026-12-13T21:47:48.388993Z", relaySize: 481,
	relayHash: "bf0bd1c1f24fb9d723e2e1f4a4e297077d1b8ebe894bc9a19f196e59d2597573",
	readyHash: "7d5602d4d36c65ff0eae08f269248c899351444e25f07c50ac22931657b39036",
}

var ninthTarget = recoveryTarget{
	pins: map[string]string{
		"tenant": "3056064b-320d-45b2-a918-5678790372e4", "attempt": "c02f97ba-6aa7-4874-a4ad-25bfdf0b0199",
		"interaction": "b9d078bb-3d88-4bfc-afaa-db1941e4d5e2", "generation": "f0c810c7-d315-486d-b736-a72ac400e108",
		"runtime": "8e01c5b2-db34-4228-98b7-275f8c3586d4", "core": "c06289c7-9372-4a65-a201-ed7c8d22f70f",
		"boot": "7f85887a-a82b-47d5-93a4-acc786295c0e", "observation": "d1bd8321-e893-489a-a62c-002c874ea30c",
		"voicePod": "bbef7c9f-976b-4927-9bf2-e32bb2a56a80", "binding": "8e3fe81b-5b7e-4442-88cb-e7cd93c1fe64",
		"queue": "1914d44d-16ec-4b9a-8574-0b0e9f5daac8", "agent": "47e0293a-7732-44dc-a611-007b9fc5c3c1",
		"reserveRequest": "10b544b7-3679-44d1-8283-3acecbbeaa86", "browserRequest": "ba7c0fe2-df3c-4fab-b0be-4f2577f64725",
		"tokenDigest": "509205ae6a177e862eea2407103383c593949e5843909729b01b8f754d1a18dc",
		"planDigest":  "6113a2cfc729914efb4d3f52c912ca968322cc8d4e0ba7a07b2790ab7d912de7",
		"checkoutAt":  "2026-12-13 22:35:14.21465+00", "leaseDigest": "5a737751458659bf024cccea1565a4853bf2b80604450f416f72ea7178dcb281",
		"answerAt": "2026-12-13 22:35:14.731114+00", "answerDigest": "a3b00477193665ba0ec0467e7db517975ee2d19d1673f816f82b3ccbd234d14e",
		"readyAt": "2026-12-13 22:35:15.593036+00", "readyUntil": "2026-12-13 22:35:20.593036+00",
		"claimProof": "e384461373dbcb3766eee86941cc3743da740f303a1c8899a5da4c38ea604685",
		"issuedAt":   "2026-12-13 22:35:16.245016+00", "deadline": "2026-12-13 22:35:26.421121+00",
		"challenge": "4404dbd1-a427-4687-af3f-6ec9a463d904", "recipient": "5d79b603-145d-4ce6-b0b9-30df1bd47a15",
		"preparationRequest": "2355bd7b-c512-4d43-8fde-fd6c154ad4fc", "preparationAt": "2026-12-13 22:35:12.553812+00",
		"custodyDigest": "8eb5015edfefc2d37c75e275d759e8cb9cbb19ee427ce0dc99d85c624a119e9d",
	},
	planIssued: "2026-12-13T22:35:16.245016Z", planDeadline: "2026-12-13T22:35:26.421121Z", relaySize: 482,
	relayHash:   "c72adf0df928e8ae7233715b37b02ad8b03ba7f2b555e5bd6023b770610bd512",
	readyHash:   "c8c6629e2b08df4e16fad696fb03df0eb523cf2d98e413f16e6df8eea6993cf0",
	terminalLeg: "bc06a8de-0ef9-48e0-a1a3-7ce10dc1d6af", terminalMicro: 1797201317659940,
}
