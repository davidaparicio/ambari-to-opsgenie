package internal

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/davidaparicio/ambari-to-opsgenie/api/types"
	"github.com/davidaparicio/ambari-to-opsgenie/util"
)

const ERROR_STATUS_CODE = 299

var ErrStatusCode = errors.New("HTTP Error")

// ErrNoItems means that the answer is not a list of alerts. It must not be
// read as "no alert", which would close all the Opsgenie ones.
var ErrNoItems = errors.New("no items in the Ambari response")

// ambariClient is shared by all the calls, to reuse the connections.
var ambariClient = &http.Client{
	Timeout: 30 * time.Second,
	Transport: &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		IdleConnTimeout: 90 * time.Second,
	},
}

// GetAmbariAlert calls the Ambari API to retrieve all alerts of a Hadoop cluster
func GetAmbariAlert(ctx context.Context, c *util.Config) (alert []types.Item, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.V.GetString("ambari.url_unencrypted"), nil)
	if err != nil {
		c.L.WithError(err).Error("creating the HTTP NewRequest")
		return nil, err
	}

	req.SetBasicAuth(c.V.GetString("ambari.username_unencrypted"), c.V.GetString("ambari.password"))

	resp, err := ambariClient.Do(req)
	if err != nil {
		c.L.WithError(err).Error("sending the HTTP request")
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= ERROR_STATUS_CODE {
		return nil, httpError(resp.Status)
	}

	//read body
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		c.L.WithError(err).Error("reading the HTTP body")
		return nil, err
	}

	responseAlert := types.ResponseAlert{}

	err = json.Unmarshal(body, &responseAlert)
	if err != nil {
		c.L.WithError(err).Error("unmarshaling the JSON body")
		return nil, err
	}

	if responseAlert.Items == nil {
		return nil, ErrNoItems
	}

	alert = responseAlert.Items
	return
}

func httpError(statusCode string) error {
	return fmt.Errorf("OperationUnknown %w : %s", ErrStatusCode, statusCode)
}
