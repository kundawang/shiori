package config

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func TestHostnameVariable(t *testing.T) {
	os.Setenv("HOSTNAME", "test_hostname")
	defer os.Unsetenv("HOSTNAME")

	log := logrus.New()
	cfg := ParseServerConfiguration(context.TODO(), log)

	require.Equal(t, "test_hostname", cfg.Hostname)
}

// TestBackwardsCompatibility tests that the old environment variables changed from 1.5.5 onwards
// are still supported and working with the new configuration system.
func TestBackwardsCompatibility(t *testing.T) {
	for _, env := range []struct {
		env  string
		want string
		eval func(t *testing.T, cfg *Config)
	}{
		{"HOSTNAME", "test_hostname", func(t *testing.T, cfg *Config) {
			require.Equal(t, "test_hostname", cfg.Hostname)
		}},
		{"SHIORI_DIR", "test", func(t *testing.T, cfg *Config) {
			require.Equal(t, "test", cfg.Storage.DataDir)
		}},
		{"SHIORI_DBMS", "test", func(t *testing.T, cfg *Config) {
			require.Equal(t, "test", cfg.Database.DBMS)
		}},
	} {
		t.Run(env.env, func(t *testing.T) {
			os.Setenv(env.env, env.want)
			t.Cleanup(func() {
				os.Unsetenv(env.env)
			})

			log := logrus.New()
			cfg := ParseServerConfiguration(context.Background(), log)
			env.eval(t, cfg)
		})
	}
}

func TestReadDotEnv(t *testing.T) {
	log := logrus.New()

	for _, testCase := range []struct {
		name string
		line string
		env  map[string]string
	}{
		{"empty", "", map[string]string{}},
		{"comment", "# comment", map[string]string{}},
		{"ignore invalid lines", "invalid line", map[string]string{}},
		{"single variable", "SHIORI_HTTP_PORT=9999", map[string]string{"SHIORI_HTTP_PORT": "9999"}},
		{"multiple variable", "SHIORI_HTTP_PORT=9999\nSHIORI_HTTP_SECRET_KEY=123123", map[string]string{"SHIORI_HTTP_PORT": "9999", "SHIORI_HTTP_SECRET_KEY": "123123"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			tmpDir, err := os.MkdirTemp("", "")
			require.NoError(t, err)
			require.NoError(t, os.Chdir(tmpDir))

			// Write the .env file in the temporary directory
			handler, err := os.OpenFile(".env", os.O_CREATE|os.O_WRONLY, 0655)
			require.NoError(t, err)
			handler.Write([]byte(testCase.line + "\n"))
			handler.Close()

			e := readDotEnv(log)

			require.Equal(t, testCase.env, e)
		})
	}

	t.Run("no file", func(t *testing.T) {
		tmpDir, err := os.MkdirTemp("", "")
		require.NoError(t, err)
		require.NoError(t, os.Chdir(tmpDir))

		e := readDotEnv(log)

		require.Equal(t, map[string]string{}, e)
	})
}

func TestConfigSetDefaults(t *testing.T) {
	log := logrus.New()
	cfg := ParseServerConfiguration(context.TODO(), log)
	cfg.SetDefaults(log, false)

	require.NotEmpty(t, cfg.Http.SecretKey)
	require.NotEmpty(t, cfg.Storage.DataDir)
	require.NotEmpty(t, cfg.Database.URL)
}

func TestConfigIsValid(t *testing.T) {
	log := logrus.New()

	t.Run("valid configuration", func(t *testing.T) {
		cfg := ParseServerConfiguration(context.TODO(), log)
		cfg.SetDefaults(log, false)
		require.NoError(t, cfg.IsValid())
	})

	t.Run("invalid http root path", func(t *testing.T) {
		cfg := ParseServerConfiguration(context.TODO(), log)
		cfg.Http.RootPath = "/invalid"
		require.Error(t, cfg.IsValid())
	})
}

func TestLoginRateLimitConfig(t *testing.T) {
	log := logrus.New()

	t.Run("defaults are enabled with sane values", func(t *testing.T) {
		cfg := ParseServerConfiguration(context.TODO(), log)
		require.True(t, cfg.Http.LoginRateLimitEnabled)
		require.Positive(t, cfg.Http.LoginRateLimitMaxTries)
		require.Positive(t, cfg.Http.LoginRateLimitWindow)
		require.Positive(t, cfg.Http.LoginRateLimitCooldown)
		require.NoError(t, cfg.Http.IsValid())
	})

	t.Run("environment variables are parsed", func(t *testing.T) {
		t.Setenv("SHIORI_HTTP_LOGIN_RATE_LIMIT_ENABLED", "false")
		t.Setenv("SHIORI_HTTP_LOGIN_RATE_LIMIT_MAX_TRIES", "7")
		t.Setenv("SHIORI_HTTP_LOGIN_RATE_LIMIT_WINDOW", "20m")
		t.Setenv("SHIORI_HTTP_LOGIN_RATE_LIMIT_COOLDOWN", "2m")

		cfg := ParseServerConfiguration(context.TODO(), log)
		require.False(t, cfg.Http.LoginRateLimitEnabled)
		require.Equal(t, 7, cfg.Http.LoginRateLimitMaxTries)
		require.Equal(t, 20*time.Minute, cfg.Http.LoginRateLimitWindow)
		require.Equal(t, 2*time.Minute, cfg.Http.LoginRateLimitCooldown)
	})

	t.Run("disabled bypasses validation", func(t *testing.T) {
		cfg := ParseServerConfiguration(context.TODO(), log)
		cfg.Http.LoginRateLimitEnabled = false
		cfg.Http.LoginRateLimitMaxTries = 0
		cfg.Http.LoginRateLimitWindow = 0
		cfg.Http.LoginRateLimitCooldown = 0
		require.NoError(t, cfg.Http.IsValid())
	})

	for _, invalid := range []struct {
		name   string
		apply  func(cfg *Config)
		errMsg string
	}{
		{"zero max tries", func(cfg *Config) { cfg.Http.LoginRateLimitMaxTries = 0 }, "max tries"},
		{"zero window", func(cfg *Config) { cfg.Http.LoginRateLimitWindow = 0 }, "window"},
		{"zero cooldown", func(cfg *Config) { cfg.Http.LoginRateLimitCooldown = 0 }, "cooldown"},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			cfg := ParseServerConfiguration(context.TODO(), log)
			invalid.apply(cfg)
			err := cfg.Http.IsValid()
			require.Error(t, err)
			require.Contains(t, err.Error(), invalid.errMsg)
		})
	}
}
