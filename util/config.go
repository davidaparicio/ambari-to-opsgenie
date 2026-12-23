package util

import (
	"bytes"
	"fmt"
	"os"
	"time"

	"github.com/getsops/sops/v3/decrypt"
	"github.com/opsgenie/opsgenie-go-sdk-v2/alert"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

// A Config specifies the configuration for alerts.
type Config struct {
	V           *viper.Viper
	L           *logrus.Logger
	AlertClient *alert.Client
}

const ageKeyFile = "secrets/age.key"

// LoadConfig reads encrypted configuration from file or environment variables.
// SOPS guide: https://blog.gitguardian.com/a-comprehensive-guide-to-sops/
func LoadConfig(c *Config) (err error) {
	// Set logrus logger, before using it
	c.ConfigLogger()

	// SOPS/AGE preparation, check SOPS_AGE_KEY_FILE OS variable
	if _, ok := os.LookupEnv("SOPS_AGE_KEY_FILE"); !ok {
		// Set the hardcoded constant of ageKeyFile
		err = os.Setenv("SOPS_AGE_KEY_FILE", ageKeyFile)
		if err != nil {
			c.L.WithError(err).Error("Fail to set the OS environment variable")
		}
	}

	// Decrypt using AGE key
	actualCleartextData, err := decrypt.File("configs/config.enc.yaml", "yaml")
	if err != nil {
		c.L.WithError(err).Error("Decrypt config file fail")
	}

	// Read decrypted configuration with Viper
	c.V = viper.New()
	c.V.SetConfigType("yaml")
	if err = c.V.ReadConfig(bytes.NewBuffer(actualCleartextData)); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); ok {
			c.L.WithError(err).Error("Config file not found. Fail to init config")
		} else {
			c.L.WithError(err).Error("Config file found but viper fails to ReadConfig")
		}
	}

	// Configure the correct logrus level
	logLevel, err := logrus.ParseLevel(c.V.GetString("loglevel_unencrypted"))
	if err == nil {
		c.L.SetLevel(logLevel)
	} else {
		c.L.SetLevel(logrus.DebugLevel)
	}
	return
}

// Interval reads a duration, which must be positive.
func (c *Config) Interval(key string) (time.Duration, error) {
	interval, err := time.ParseDuration(c.V.GetString(key))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	if interval <= 0 {
		return 0, fmt.Errorf("%s: %s is not positive", key, interval)
	}
	return interval, nil
}
