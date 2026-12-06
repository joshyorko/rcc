package operations_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/joshyorko/rcc/hamlet"
	"github.com/joshyorko/rcc/operations"
	"github.com/joshyorko/rcc/settings"
)

func TestCanGetEphemeralDefaultEndpointAccountByName(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	ephemeral := "1111:000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000"
	sut := operations.AccountByName(ephemeral)
	wont_be.Nil(sut)
	must_be.Equal("Ephemeral", sut.Account)
	must_be.Equal("1111", sut.Identifier)
	must_be.Equal(settings.Global.DefaultEndpoint(), sut.Endpoint)
	must_be.Equal("000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000", sut.Secret)
	wont_be.True(sut.Default)
}

func TestCanGetEphemeralCustomEndpointAccountByName(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	ephemeral := "1234:002000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000400:https://www.api.fi/hit"
	sut := operations.AccountByName(ephemeral)
	wont_be.Nil(sut)
	must_be.Equal("Ephemeral", sut.Account)
	must_be.Equal("1234", sut.Identifier)
	must_be.Equal("https://www.api.fi/hit", sut.Endpoint)
	must_be.Equal("002000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000400", sut.Secret)
	wont_be.True(sut.Default)
}

func TestCanCreateAndDeleteAccount(t *testing.T) {
	// RCC reads its proxy settings during package initialization.
	if os.Getenv("RCC_TEST_ACCOUNT_CHILD") != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCanCreateAndDeleteAccount$")
		cmd.Env = append(os.Environ(), "ROBOCORP_HOME="+t.TempDir(), "RCC_TEST_ACCOUNT_CHILD=1")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("isolated account deletion: %v\n%s", err, output)
		}
		return
	}
	must_be, wont_be := hamlet.Specifications(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/token-vendor-v1/credential" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		http.Error(w, "remote deletion denied", http.StatusForbidden)
	}))
	defer server.Close()
	operations.UpdateCredentials("dele", server.URL, "42", "long_answer")
	sut := operations.AccountByName("dele")
	wont_be.Nil(sut)
	must_be.Equal("42.long_a", sut.CacheKey())
	err := sut.Delete(5 * time.Second)
	if err == nil || !strings.Contains(err.Error(), "remote deletion denied") {
		t.Fatalf("remote deletion returned %v", err)
	}
	sut = operations.AccountByName("dele")
	must_be.Nil(sut)
}
