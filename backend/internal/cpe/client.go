package cpe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxResponseBytes membatasi balasan NBI yang dibaca (pola
// collector router 16 MiB). Host pemanggil cpe/test bebas,
// jadi server pembanjir tidak boleh menghabiskan memori
// backend bersama lewat decode []map[string]any tak terbatas
// (Galang Batch 18 S1). Proyeksi _id dan satu dokumen modem
// jauh di bawah batas ini.
const maxResponseBytes = 16 << 20

var (
	ErrDeviceNotFound = errors.New("perangkat tidak ditemukan di GenieACS")
	ErrTaskConflict   = errors.New("konflik antrean task di GenieACS")
	ErrDeviceOffline  = errors.New("perangkat tidak merespons connection request (kemungkinan offline)")
	ErrUnauthorized   = errors.New("kredensial NBI ditolak")
)

// StatusError: NBI menjawab status non-200 pada baca daftar
// perangkat. Batch 16 membutuhkannya untuk membedakan 404
// (legacy fetchArray -> null) dari kegagalan lain tanpa
// mengurai pesan error.
type StatusError struct{ Status int }

func (e *StatusError) Error() string {
	return fmt.Sprintf("nbi list devices status %d", e.Status)
}

type Config struct {
	BaseURL  string
	Username string
	Password string
	Timeout  time.Duration
}

type Client struct {
	cfg        Config
	httpClient *http.Client
}

func NewClient(cfg Config) *Client {
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:7557"
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &Client{
		cfg: Config{
			BaseURL:  baseURL,
			Username: cfg.Username,
			Password: cfg.Password,
			Timeout:  timeout,
		},
		httpClient: &http.Client{Timeout: timeout},
	}
}

func (c *Client) req(ctx context.Context, method, path string, body any) (*http.Response, error) {
	targetURL := c.cfg.BaseURL + path
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal request body: %w", err)
		}
		reader = bytes.NewReader(buf)
	}

	req, err := http.NewRequestWithContext(ctx, method, targetURL, reader)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.cfg.Username != "" || c.cfg.Password != "" {
		req.SetBasicAuth(c.cfg.Username, c.cfg.Password)
	}

	res, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http execute %s %s: %w", method, targetURL, err)
	}
	return res, nil
}

// ListDevices mengambil daftar perangkat mentah dari GenieACS NBI.
func (c *Client) ListDevices(ctx context.Context, queryJSON string) ([]map[string]any, error) {
	return c.ListDevicesProjected(ctx, queryJSON, "")
}

// ListDevicesProjected mengambil daftar perangkat dengan proyeksi parameter tertentu.
func (c *Client) ListDevicesProjected(ctx context.Context, queryJSON string, projection string) ([]map[string]any, error) {
	p := "/devices"
	params := url.Values{}
	if queryJSON != "" {
		params.Set("query", queryJSON)
	}
	if projection != "" {
		params.Set("projection", projection)
	}
	if encoded := params.Encode(); encoded != "" {
		// Legacy encodeURIComponent: spasi %20, bukan +
		// url.Values.Encode.
		p += "?" + strings.ReplaceAll(encoded, "+", "%20")
	}
	res, err := c.req(ctx, http.MethodGet, p, nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return nil, &StatusError{Status: res.StatusCode}
	}

	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("decode devices: %w", err)
	}
	if len(body) > maxResponseBytes {
		// Awalan "decode devices:" agar pemanggil Batch 18
		// memetakannya ke pesan legacy "bukan JSON yang valid".
		return nil, fmt.Errorf("decode devices: balasan GenieACS lebih dari %d MB", maxResponseBytes>>20)
	}
	var devices []map[string]any
	if err := json.Unmarshal(body, &devices); err != nil {
		return nil, fmt.Errorf("decode devices: %w", err)
	}
	return devices, nil
}

// GetDevice mengambil satu dokumen perangkat lengkap dari GenieACS NBI.
func (c *Client) GetDevice(ctx context.Context, deviceID string) (map[string]any, error) {
	// Batch 16: query JSON di-marshal (legacy JSON.stringify);
	// Sprintf lama menyimpang untuk id ber-" atau \.
	raw, err := json.Marshal(map[string]string{"_id": deviceID})
	if err != nil {
		return nil, err
	}
	q := string(raw)
	devices, err := c.ListDevices(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(devices) == 0 {
		return nil, ErrDeviceNotFound
	}
	return devices[0], nil
}

// PostTask mengirim task RPC TR-069 ke satu perangkat di GenieACS NBI.
func (c *Client) PostTask(ctx context.Context, deviceID string, task map[string]any, connectionRequest bool, waitMs int) (statusCode int, taskID string, err error) {
	escapedID := url.PathEscape(deviceID)
	path := fmt.Sprintf("/devices/%s/tasks", escapedID)
	if connectionRequest {
		if waitMs > 0 {
			path += fmt.Sprintf("?connection_request&timeout=%d", waitMs)
		} else {
			path += "?connection_request"
		}
	}

	res, err := c.req(ctx, http.MethodPost, path, task)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()

	statusCode = res.StatusCode
	var resBody map[string]any
	// Cap sama S1: balasan task pembanjir dipotong, taskId
	// kosong, pemetaan status di bawah tidak berubah.
	if body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1)); err == nil &&
		len(body) <= maxResponseBytes {
		_ = json.Unmarshal(body, &resBody)
	}
	if tid, ok := resBody["_id"].(string); ok {
		taskID = tid
	}

	switch statusCode {
	case http.StatusOK, http.StatusAccepted:
		return statusCode, taskID, nil
	case http.StatusNotFound:
		return statusCode, taskID, ErrDeviceNotFound
	case http.StatusConflict:
		return statusCode, taskID, ErrTaskConflict
	case http.StatusGatewayTimeout:
		return statusCode, taskID, ErrDeviceOffline
	case http.StatusUnauthorized, http.StatusForbidden:
		return statusCode, taskID, ErrUnauthorized
	default:
		return statusCode, taskID, fmt.Errorf("nbi task failed with status %d", statusCode)
	}
}

// DeleteTask menghapus task antrean dari GenieACS NBI.
func (c *Client) DeleteTask(ctx context.Context, taskID string) error {
	escapedID := url.PathEscape(taskID)
	res, err := c.req(ctx, http.MethodDelete, fmt.Sprintf("/tasks/%s", escapedID), nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusOK || res.StatusCode == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("delete task status %d", res.StatusCode)
}
