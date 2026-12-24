package main

import "testing"

func TestReturnIdentityRequiresAuthenticatedPark(t *testing.T) {
	park := admissionESL(testESLCallEvent("CHANNEL_PARK"))
	auth := "\"variable_sip_authorized\":\"true\",\"variable_sip_auth_username\":\"" + testCoreID + "\""
	identity := "\"variable_poutine_callback_identity\":\"" + testCoreID + "\""
	for _, tc := range []struct{ attrs, want string }{
		{identity, ""}, {auth, ""}, {auth + "," + identity, testCoreID},
		{auth + "," + identity + "," + identity, ""},
		{auth + ",\"variable_sip_h_X-Poutine-Callback-Identity\":\"" + testCoreID + "\"", ""},
		{auth + ",\"variable_poutine_callback_identity\":\"" + testLegID + "\"", ""},
	} {
		e, err := decodeESLEvent([]byte(eslAdd(park, tc.attrs)))
		if err != nil || e.ReturnIdentity != tc.want {
			t.Fatal(tc, err, e.ReturnIdentity)
		}
	}
}
