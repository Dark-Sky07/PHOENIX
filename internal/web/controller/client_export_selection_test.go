package controller

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSelectedClientExportEmails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name string
		url  string
		want []string
		err  bool
	}{
		{name: "full export omits selection", url: "/panel/api/clients/export", want: nil},
		{name: "selected values are trimmed", url: "/panel/api/clients/export?email=%20alice%40example.test%20&email=bob%40example.test", want: []string{"alice@example.test", "bob@example.test"}},
		{name: "comma is preserved inside an account label", url: "/panel/api/clients/export?email=client%2Cwith-comma", want: []string{"client,with-comma"}},
		{name: "blank selection is rejected instead of becoming a full export", url: "/panel/api/clients/export?email=", err: true},
		{name: "empty member is rejected", url: "/panel/api/clients/export?email=alice%40example.test&email=&email=bob%40example.test", err: true},
		{name: "ambiguous legacy comma selection is rejected", url: "/panel/api/clients/export?emails=alice%40example.test,bob%40example.test", err: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodGet, tc.url, nil)
			got, err := selectedClientExportEmails(ctx)
			if (err != nil) != tc.err {
				t.Fatalf("selectedClientExportEmails() error = %v, want error=%v", err, tc.err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("selectedClientExportEmails() = %#v, want %#v", got, tc.want)
			}
		})
	}
}
