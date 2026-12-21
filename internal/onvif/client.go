// Package onvif implements the small subset of ONVIF needed by the viewer:
// device information, media profiles/stream URI and PTZ control.
package onvif

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"webcam/internal/redact"
)

const (
	nsDevice = "http://www.onvif.org/ver10/device/wsdl"
	nsMedia  = "http://www.onvif.org/ver10/media/wsdl"
	nsPTZ    = "http://www.onvif.org/ver20/ptz/wsdl"
	nsSchema = "http://www.onvif.org/ver10/schema"
)

const (
	wsseNS = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd"
	wsuNS  = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd"

	passwordDigestType = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-username-token-profile-1.0#PasswordDigest"
	base64EncodingType = "http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-soap-message-security-1.0#Base64Binary"

	velocityPanTiltSpace = "http://www.onvif.org/ver10/tptz/PanTiltSpaces/VelocityGenericSpace"
	velocityZoomSpace    = "http://www.onvif.org/ver10/tptz/ZoomSpaces/VelocityGenericSpace"
)

// Credentials are the ONVIF username token credentials.
type Credentials struct {
	Username string
	Password string
}

// Client is a minimal ONVIF SOAP 1.2 client.
type Client struct {
	baseURL   string
	deviceURL string
	creds     Credentials
	http      *http.Client
	now       func() time.Time
	rand      io.Reader

	svcMu     sync.Mutex
	svcLoaded bool
	services  map[string]string
}

// NewClient creates a client for http://host:port/onvif/device_service.
func NewClient(host string, port int, user, pass string) *Client {
	base := "http://" + net.JoinHostPort(host, strconv.Itoa(port))
	return &Client{
		baseURL:   base,
		deviceURL: base + "/onvif/device_service",
		creds:     Credentials{Username: user, Password: pass},
		http:      &http.Client{Timeout: 10 * time.Second},
		now:       time.Now,
		rand:      rand.Reader,
		services:  map[string]string{},
	}
}

// DeviceInfo is the subset of GetDeviceInformation we display.
type DeviceInfo struct {
	Manufacturer    string
	Model           string
	FirmwareVersion string
	SerialNumber    string
	HardwareID      string
}

// Profile is an ONVIF media profile.
type Profile struct {
	Token string
	Name  string
}

func (c *Client) securityHeader() (string, error) {
	nonce := make([]byte, 16)
	if _, err := io.ReadFull(c.rand, nonce); err != nil {
		return "", fmt.Errorf("генерация nonce: %w", err)
	}
	created := c.now().UTC().Format("2006-01-02T15:04:05Z")
	h := sha1.New()
	h.Write(nonce)
	h.Write([]byte(created))
	h.Write([]byte(c.creds.Password))
	digest := base64.StdEncoding.EncodeToString(h.Sum(nil))
	nonceB64 := base64.StdEncoding.EncodeToString(nonce)

	return fmt.Sprintf(
		`<wsse:Security s:mustUnderstand="1" xmlns:wsse="%s" xmlns:wsu="%s">`+
			`<wsse:UsernameToken><wsse:Username>%s</wsse:Username>`+
			`<wsse:Password Type="%s">%s</wsse:Password>`+
			`<wsse:Nonce EncodingType="%s">%s</wsse:Nonce>`+
			`<wsu:Created>%s</wsu:Created></wsse:UsernameToken></wsse:Security>`,
		wsseNS, wsuNS, xmlEscape(c.creds.Username), passwordDigestType, digest, base64EncodingType, nonceB64, created,
	), nil
}

func (c *Client) envelope(body string) (string, error) {
	header, err := c.securityHeader()
	if err != nil {
		return "", err
	}
	return `<?xml version="1.0" encoding="UTF-8"?>` +
		`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"` +
		` xmlns:tds="` + nsDevice + `" xmlns:trt="` + nsMedia + `"` +
		` xmlns:tptz="` + nsPTZ + `" xmlns:tt="` + nsSchema + `">` +
		header + `<s:Body>` + body + `</s:Body></s:Envelope>`, nil
}

func (c *Client) doRaw(ctx context.Context, endpoint, action, body string) ([]byte, error) {
	env, err := c.envelope(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(env))
	if err != nil {
		return nil, errors.New(c.cleanText(err.Error()))
	}
	req.Header.Set("Content-Type", "application/soap+xml; charset=utf-8")
	req.Header.Set("SOAPAction", `"`+action+`"`)
	req.Close = true

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, errors.New(c.cleanText(err.Error()))
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("чтение ответа ONVIF: %w", err)
	}
	if reason := soapFaultReason(data); reason != "" {
		return nil, errors.New(c.cleanText(reason))
	}
	if resp.StatusCode != http.StatusOK {
		summary := strings.Join(strings.Fields(string(data)), " ")
		if len(summary) > 300 {
			summary = summary[:300] + "…"
		}
		if summary == "" {
			return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, c.cleanText(summary))
	}
	return data, nil
}

func (c *Client) cleanText(s string) string {
	return redact.Text(s, c.creds.Password)
}

func soapFaultReason(data []byte) string {
	var env struct {
		Body struct {
			Fault struct {
				Code struct {
					Value   string `xml:"Value"`
					Subcode struct {
						Value string `xml:"Value"`
					} `xml:"Subcode"`
				} `xml:"Code"`
				Reason struct {
					Text string `xml:"Text"`
				} `xml:"Reason"`
			} `xml:"Fault"`
		} `xml:"Body"`
	}
	if err := xml.Unmarshal(data, &env); err != nil {
		return ""
	}
	f := env.Body.Fault
	reason := strings.TrimSpace(f.Reason.Text)
	if reason == "" {
		return ""
	}
	if f.Code.Subcode.Value != "" {
		return "ONVIF fault (" + f.Code.Subcode.Value + "): " + reason
	}
	return "ONVIF fault: " + reason
}

func (c *Client) loadServices(ctx context.Context) {
	c.svcMu.Lock()
	if c.svcLoaded {
		c.svcMu.Unlock()
		return
	}
	c.svcMu.Unlock()

	services := map[string]string{}
	data, err := c.doRaw(ctx, c.deviceURL, nsDevice+"/GetServices",
		`<tds:GetServices><tds:IncludeCapability>false</tds:IncludeCapability></tds:GetServices>`)
	if err == nil {
		var resp struct {
			Body struct {
				Response struct {
					Services []struct {
						Namespace string `xml:"Namespace"`
						XAddr     string `xml:"XAddr"`
					} `xml:"Service"`
				} `xml:"GetServicesResponse"`
			} `xml:"Body"`
		}
		if xml.Unmarshal(data, &resp) == nil {
			for _, svc := range resp.Body.Response.Services {
				ns := strings.TrimSpace(svc.Namespace)
				addr := strings.TrimSpace(svc.XAddr)
				if ns != "" && addr != "" {
					services[ns] = addr
				}
			}
		}
	}

	c.svcMu.Lock()
	if !c.svcLoaded {
		c.services = services
		c.svcLoaded = true
	}
	c.svcMu.Unlock()
}

func (c *Client) endpoint(ctx context.Context, namespace, fallbackPath string) string {
	c.loadServices(ctx)
	c.svcMu.Lock()
	addr := c.services[namespace]
	c.svcMu.Unlock()
	if addr != "" {
		return addr
	}
	return c.baseURL + fallbackPath
}

// GetDeviceInformation returns manufacturer, model, firmware and serial number.
func (c *Client) GetDeviceInformation(ctx context.Context) (DeviceInfo, error) {
	data, err := c.doRaw(ctx, c.deviceURL, nsDevice+"/GetDeviceInformation", `<tds:GetDeviceInformation/>`)
	if err != nil {
		return DeviceInfo{}, fmt.Errorf("ONVIF GetDeviceInformation: %w", err)
	}
	var resp struct {
		Body struct {
			Response struct {
				Manufacturer    string `xml:"Manufacturer"`
				Model           string `xml:"Model"`
				FirmwareVersion string `xml:"FirmwareVersion"`
				SerialNumber    string `xml:"SerialNumber"`
				HardwareID      string `xml:"HardwareId"`
			} `xml:"GetDeviceInformationResponse"`
		} `xml:"Body"`
	}
	if err := xml.Unmarshal(data, &resp); err != nil {
		return DeviceInfo{}, fmt.Errorf("ONVIF GetDeviceInformation: разбор ответа: %w", err)
	}
	r := resp.Body.Response
	return DeviceInfo{
		Manufacturer:    strings.TrimSpace(r.Manufacturer),
		Model:           strings.TrimSpace(r.Model),
		FirmwareVersion: strings.TrimSpace(r.FirmwareVersion),
		SerialNumber:    strings.TrimSpace(r.SerialNumber),
		HardwareID:      strings.TrimSpace(r.HardwareID),
	}, nil
}

type profilesResponse struct {
	Body struct {
		Response struct {
			Profiles []struct {
				Token string `xml:"token,attr"`
				Name  string `xml:"Name"`
			} `xml:"Profiles"`
		} `xml:"GetProfilesResponse"`
	} `xml:"Body"`
}

// GetProfiles returns media profiles in device order.
func (c *Client) GetProfiles(ctx context.Context) ([]Profile, error) {
	endpoint := c.endpoint(ctx, nsMedia, "/onvif/media_service")
	data, err := c.doRaw(ctx, endpoint, nsMedia+"/GetProfiles", `<trt:GetProfiles/>`)
	if err != nil {
		return nil, fmt.Errorf("ONVIF GetProfiles: %w", err)
	}
	var resp profilesResponse
	if err := xml.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("ONVIF GetProfiles: разбор ответа: %w", err)
	}
	profiles := make([]Profile, 0, len(resp.Body.Response.Profiles))
	for _, p := range resp.Body.Response.Profiles {
		token := strings.TrimSpace(p.Token)
		if token == "" {
			continue
		}
		profiles = append(profiles, Profile{Token: token, Name: strings.TrimSpace(p.Name)})
	}
	if len(profiles) == 0 {
		return nil, errors.New("ONVIF GetProfiles: камера не вернула профили")
	}
	return profiles, nil
}

// GetStreamURI returns the RTSP URI for a media profile token.
func (c *Client) GetStreamURI(ctx context.Context, token string) (string, error) {
	endpoint := c.endpoint(ctx, nsMedia, "/onvif/media_service")
	body := `<trt:GetStreamUri><trt:StreamSetup><tt:Stream>RTP-Unicast</tt:Stream>` +
		`<tt:Transport><tt:Protocol>RTSP</tt:Protocol></tt:Transport></trt:StreamSetup>` +
		`<trt:ProfileToken>` + xmlEscape(token) + `</trt:ProfileToken></trt:GetStreamUri>`
	data, err := c.doRaw(ctx, endpoint, nsMedia+"/GetStreamUri", body)
	if err != nil {
		return "", fmt.Errorf("ONVIF GetStreamUri: %w", err)
	}
	var resp struct {
		Body struct {
			Response struct {
				MediaURI struct {
					URI string `xml:"Uri"`
				} `xml:"MediaUri"`
			} `xml:"GetStreamUriResponse"`
		} `xml:"Body"`
	}
	if err := xml.Unmarshal(data, &resp); err != nil {
		return "", fmt.Errorf("ONVIF GetStreamUri: разбор ответа: %w", err)
	}
	uri := strings.TrimSpace(resp.Body.Response.MediaURI.URI)
	if uri == "" {
		return "", errors.New("ONVIF GetStreamUri: камера вернула пустой URI")
	}
	return uri, nil
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func formatNumber(v float64) string {
	s := strconv.FormatFloat(v, 'f', 4, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}
