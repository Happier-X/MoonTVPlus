package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestUpdateStatusKeepsPackageLinesSeparate(t *testing.T) {
	for _, test := range []struct{ manifest, contains string }{
		{`{"version":"1.9.42","versionCode":52,"apk":{"name":"moontvplus-phone-latest.apk"}}`, "正式版 1.9.42"},
		{`{"version":"0.3.0","versionCode":300,"packageName":"com.moontvplus.mygo.preview"}`, "有 MyGo 预览更新"},
		{`{"version":"0.2.2","versionCode":202,"apk":{"packageName":"com.moontvplus.mygo.preview"}}`, "最新版本"},
		{`{"version":"1.9.42","versionCode":999}`, "未提供可识别"},
		{`{"version":"1.9.42","versionCode":999,"packageName":"example.unrelated","apk":{"name":"moontvplus-phone-latest.apk"}}`, "未提供可识别"},
	} {
		var item updateManifest
		if err := json.Unmarshal([]byte(test.manifest), &item); err != nil {
			t.Fatal(err)
		}
		if got := updateStatus(item); !strings.Contains(got, test.contains) {
			t.Errorf("%s: got %q, want %q", test.manifest, got, test.contains)
		}
	}
}
