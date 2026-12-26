package entity

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConnectorValidate(t *testing.T) {
	stdio := func(name string) Connector { return Connector{Name: name, Transport: TransportStdio, Command: "x"} }
	web := func(link string) Connector { return Connector{Name: "a", Transport: TransportHTTP, URL: link} }
	for _, c := range []Connector{
		stdio("files"), stdio("Мои файлы"), stdio(strings.Repeat("a", 250)),
		web("http://localhost:1/x"), web("https://127.0.0.1/"), web("http://[::1]:80/"), web("http://LOCALHOST"),
	} {
		require.NoError(t, c.Validate(), "%+v", c)
	}
	allowed := stdio("a")
	allowed.Env = map[string]string{"GITHUB_TOKEN": "x", "PATH": "/bin", "PYTHONUNBUFFERED": "1", "LDFLAGS": "x"}
	require.NoError(t, allowed.Validate())
	for _, key := range []string{"LD_PRELOAD", "NODE_OPTIONS", "https_proxy", " HOME", "PYTHONPATH", "npm_config_registry", "BASH_FUNC_x%%"} {
		c := stdio("a")
		c.Env = map[string]string{key: "x"}
		require.ErrorContains(t, c.Validate(), "is not allowed", key)
	}
	withEnv := stdio("a")
	withEnv.Env = map[string]string{"A=B": "c"}
	for _, c := range []Connector{
		stdio(""), stdio(" a"), stdio("a/b"), stdio(`a\b`), stdio("a--b"), stdio("a\nb"), stdio("__proto__"), stdio(strings.Repeat("a", 251)),
		{Name: "a", Transport: TransportStdio, Command: " "}, {Name: "a", Command: "x"}, withEnv,
		web(""), web("localhost:80"), web("file:///etc/passwd"), web("http://example.com"), web("http://localhost.example.com"),
		web("http://127.0.0.1@example.com/"), web("http://user:pw@localhost/"), web("http://0.0.0.0/"),
	} {
		require.Error(t, c.Validate(), "%+v", c)
	}
	assert.NotContains(t, web("http://local host/?token=hunter2").Validate().Error(), "hunter2")
}

func TestConnectorSecrets(t *testing.T) {
	c := Connector{
		Env:     map[string]string{"GITHUB_TOKEN": "token-1", "MY_API_KEY": "key-22", "DB_PASSWORD": "abc", "ROOT": "/home/me", "KEYBOARD": "us-intl"},
		Headers: map[string]string{"Authorization": "Bearer abcdefgh"},
	}
	// Longest first; too short values and ordinary variables stay readable.
	assert.Equal(t, []string{"Bearer abcdefgh", "abcdefgh", "token-1", "key-22"}, c.Secrets())
}

func TestConnectorID(t *testing.T) {
	assert.Equal(t, "user-a", ConnectorID("a"))
	assert.Equal(t, "a", ConnectorName("user-a"))
	assert.Equal(t, "user-a", ConnectorName(ConnectorID("user-a")), "a name with the prefix")
	assert.Equal(t, "user-", ConnectorName("user-"))
}
