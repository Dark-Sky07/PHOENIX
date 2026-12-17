package web

import "testing"

func TestStaticAssetCacheControl(t *testing.T) {
	const want = "public, max-age=31536000, immutable"
	cases := []struct {
		name       string
		request    string
		assetsBase string
		debug      bool
		want       string
	}{
		{name: "root production asset", request: "/assets/index-abc12345.js", assetsBase: "/assets/", want: want},
		{name: "base path production asset", request: "/panel/assets/index-abc12345.js", assetsBase: "/panel/assets/", want: want},
		{name: "html is not an asset", request: "/panel/", assetsBase: "/panel/assets/", want: ""},
		{name: "similar prefix is not an asset", request: "/panel/assets-old/index.js", assetsBase: "/panel/assets/", want: ""},
		{name: "debug stays reloadable", request: "/assets/index-abc12345.js", assetsBase: "/assets/", debug: true, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := staticAssetCacheControl(tc.request, tc.assetsBase, tc.debug); got != tc.want {
				t.Fatalf("staticAssetCacheControl(%q, %q, %t) = %q, want %q", tc.request, tc.assetsBase, tc.debug, got, tc.want)
			}
		})
	}
}
