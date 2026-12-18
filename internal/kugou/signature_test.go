package kugou

import "testing"

func TestSignaturesReference(t *testing.T) {
	// Vectors generated with KuGouMusicApi util/helper.js in lite mode.
	params := map[string]any{"foo": "bar", "appid": 3116, "token": "abc123", "mid": "123456789", "dfid": "xyz", "z": 1}
	if got := SignatureAndroidParams(params, `{"a":1}`); got != "002b07b58e67c99103468a05cb66c612" {
		t.Fatalf("android signature mismatch: %s", got)
	}
	if got := SignatureAndroidParams(map[string]any{"b": "2", "a": "1"}, ""); got != "bc040a436f0cfec4f1489d8c8674833f" {
		t.Fatalf("android empty-data signature mismatch: %s", got)
	}
	webParams := map[string]any{"plat": 4, "appid": 3116, "qrcode": "key123", "dev": "ABCDEFGHIJ"}
	if got := SignatureWebParams(webParams, ""); got != "153e9e16195cc34f67927adedb2ff9b3" {
		t.Fatalf("web signature mismatch: %s", got)
	}
	if got := SignKey("c41e80a18d1448fa47086372999c7f43", "1512345678901234567", "12345", "3116"); got != "b86a2af57d66bd66034904d1d1ad3f65" {
		t.Fatalf("signKey mismatch: %s", got)
	}
	if got := SignKey("c41e80a18d1448fa47086372999c7f43", "1512345678901234567", "", "3116"); got != "09909f63ec55e2ef48023bfdddcc7082" {
		t.Fatalf("signKey no-user mismatch: %s", got)
	}
	if got := SignParamsKey("1700000000000"); got != "d0ea4884a9807886a7c7e582cda713fa" {
		t.Fatalf("signParamsKey mismatch: %s", got)
	}
}
