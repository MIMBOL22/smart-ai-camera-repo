package onvif

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	testUser = "tester"
	testPass = "test-secret-42"
)

func newTestClient(t *testing.T, srv *httptest.Server, user, pass string) *Client {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	host, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portStr)
	c := NewClient(host, port, user, pass)
	c.http = srv.Client()
	c.http.Timeout = 3 * time.Second
	c.now = func() time.Time { return time.Date(2026, 12, 19, 17, 0, 0, 0, time.UTC) }
	c.rand = bytes.NewReader(bytes.Repeat([]byte{0xAB}, 512))
	return c
}

func servicesBody(host string) string {
	return `<?xml version="1.0"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl"><s:Body><tds:GetServicesResponse>` +
		`<tds:Service><tds:Namespace>http://www.onvif.org/ver10/media/wsdl</tds:Namespace><tds:XAddr>http://` + host + `/onvif/media_service</tds:XAddr></tds:Service>` +
		`<tds:Service><tds:Namespace>http://www.onvif.org/ver20/ptz/wsdl</tds:Namespace><tds:XAddr>http://` + host + `/onvif/ptz_service</tds:XAddr></tds:Service>` +
		`<tds:Service><tds:Namespace>http://www.onvif.org/ver10/device/wsdl</tds:Namespace><tds:XAddr>http://` + host + `/onvif/device_service</tds:XAddr></tds:Service>` +
		`</tds:GetServicesResponse></s:Body></s:Envelope>`
}

func soapWrap(body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:trt="http://www.onvif.org/ver10/media/wsdl" xmlns:tptz="http://www.onvif.org/ver20/ptz/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema"><s:Body>` + body + `</s:Body></s:Envelope>`
}

func TestSecurityHeaderUsesPasswordDigest(t *testing.T) {
	nonce := bytes.Repeat([]byte{0xAB}, 16)
	created := "2026-12-19T17:00:00Z"
	sum := sha1.Sum(append(append(append([]byte{}, nonce...), []byte(created)...), []byte(testPass)...))
	wantDigest := base64.StdEncoding.EncodeToString(sum[:])
	wantNonce := base64.StdEncoding.EncodeToString(nonce)

	c := NewClient("127.0.0.1", 8899, testUser, testPass)
	c.now = func() time.Time { return time.Date(2026, 12, 19, 17, 0, 0, 0, time.UTC) }
	c.rand = bytes.NewReader(nonce)

	header, err := c.securityHeader()
	if err != nil {
		t.Fatalf("securityHeader: %v", err)
	}
	for _, want := range []string{
		`<wsse:Username>` + testUser + `</wsse:Username>`,
		`#PasswordDigest">` + wantDigest + `</wsse:Password>`,
		`#Base64Binary">` + wantNonce + `</wsse:Nonce>`,
		`<wsu:Created>` + created + `</wsu:Created>`,
		`s:mustUnderstand="1"`,
	} {
		if !strings.Contains(header, want) {
			t.Errorf("security header missing %q\n%s", want, header)
		}
	}
	if strings.Contains(header, testPass) {
		t.Fatal("security header must not contain the plaintext password")
	}
}

func TestGetDeviceInformation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch strings.Trim(r.Header.Get("SOAPAction"), `"`) {
		case nsDevice + "/GetServices":
			io.WriteString(w, servicesBody(r.Host))
		case nsDevice + "/GetDeviceInformation":
			if r.URL.Path != "/onvif/device_service" {
				t.Errorf("path = %s", r.URL.Path)
			}
			if r.Header.Get("Content-Type") != "application/soap+xml; charset=utf-8" {
				t.Errorf("content-type = %q", r.Header.Get("Content-Type"))
			}
			if !strings.Contains(string(body), "<tds:GetDeviceInformation/>") || !strings.Contains(string(body), "UsernameToken") {
				t.Errorf("unexpected request body: %s", body)
			}
			io.WriteString(w, soapWrap(`<tds:GetDeviceInformationResponse><tds:Manufacturer>H264</tds:Manufacturer><tds:Model>XM530</tds:Model><tds:FirmwareVersion>V5.00</tds:FirmwareVersion><tds:SerialNumber>SN123</tds:SerialNumber><tds:HardwareId>00001</tds:HardwareId></tds:GetDeviceInformationResponse>`))
		default:
			t.Errorf("unexpected SOAPAction %q", r.Header.Get("SOAPAction"))
			http.Error(w, "unexpected", 500)
		}
	}))
	defer srv.Close()

	info, err := newTestClient(t, srv, testUser, testPass).GetDeviceInformation(context.Background())
	if err != nil {
		t.Fatalf("GetDeviceInformation: %v", err)
	}
	if info.Manufacturer != "H264" || info.Model != "XM530" || info.FirmwareVersion != "V5.00" || info.SerialNumber != "SN123" || info.HardwareID != "00001" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestGetServicesXAddrUsedForMedia(t *testing.T) {
	var mediaPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.Trim(r.Header.Get("SOAPAction"), `"`) {
		case nsDevice + "/GetServices":
			io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl"><s:Body><tds:GetServicesResponse><tds:Service><tds:Namespace>http://www.onvif.org/ver10/media/wsdl</tds:Namespace><tds:XAddr>http://`+r.Host+`/custom/media</tds:XAddr></tds:Service></tds:GetServicesResponse></s:Body></s:Envelope>`)
		case nsMedia + "/GetProfiles":
			mediaPath = r.URL.Path
			io.WriteString(w, soapWrap(`<trt:GetProfilesResponse><trt:Profiles token="000"><tt:Name>mainStream</tt:Name></trt:Profiles><trt:Profiles token="001"><tt:Name>subStream</tt:Name></trt:Profiles></trt:GetProfilesResponse>`))
		default:
			http.Error(w, "unexpected", 500)
		}
	}))
	defer srv.Close()

	profiles, err := newTestClient(t, srv, testUser, testPass).GetProfiles(context.Background())
	if err != nil {
		t.Fatalf("GetProfiles: %v", err)
	}
	if mediaPath != "/custom/media" {
		t.Fatalf("media path = %q, want /custom/media", mediaPath)
	}
	if len(profiles) != 2 || profiles[0].Token != "000" || profiles[0].Name != "mainStream" || profiles[1].Token != "001" {
		t.Fatalf("profiles = %+v", profiles)
	}
}

func TestGetProfilesFallsBackToFixedPathWhenGetServicesFails(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := strings.Trim(r.Header.Get("SOAPAction"), `"`)
		paths = append(paths, r.URL.Path)
		switch action {
		case nsDevice + "/GetServices":
			http.Error(w, "no services", http.StatusInternalServerError)
		case nsMedia + "/GetProfiles":
			io.WriteString(w, soapWrap(`<trt:GetProfilesResponse><trt:Profiles token="000"><tt:Name>mainStream</tt:Name></trt:Profiles></trt:GetProfilesResponse>`))
		default:
			http.Error(w, "unexpected", 500)
		}
	}))
	defer srv.Close()

	profiles, err := newTestClient(t, srv, testUser, testPass).GetProfiles(context.Background())
	if err != nil {
		t.Fatalf("GetProfiles: %v", err)
	}
	if len(profiles) != 1 || profiles[0].Token != "000" {
		t.Fatalf("profiles = %+v", profiles)
	}
	if strings.Join(paths, ",") != "/onvif/device_service,/onvif/media_service" {
		t.Fatalf("requested paths = %v", paths)
	}
}

func TestGetStreamURITrimsWhitespace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch strings.Trim(r.Header.Get("SOAPAction"), `"`) {
		case nsDevice + "/GetServices":
			io.WriteString(w, servicesBody(r.Host))
		case nsMedia + "/GetStreamUri":
			if !strings.Contains(string(body), `<trt:ProfileToken>000</trt:ProfileToken>`) || !strings.Contains(string(body), `RTP-Unicast`) {
				t.Errorf("unexpected GetStreamUri body: %s", body)
			}
			io.WriteString(w, soapWrap(`<trt:GetStreamUriResponse><trt:MediaUri><tt:Uri> rtsp://192.168.0.25:554/user=admin_password=tlJwpbo6_channel=0_stream=0&amp;onvif=0.sdp?real_stream </tt:Uri></trt:MediaUri></trt:GetStreamUriResponse>`))
		default:
			http.Error(w, "unexpected", 500)
		}
	}))
	defer srv.Close()

	got, err := newTestClient(t, srv, testUser, testPass).GetStreamURI(context.Background(), "000")
	if err != nil {
		t.Fatalf("GetStreamURI: %v", err)
	}
	want := "rtsp://192.168.0.25:554/user=admin_password=tlJwpbo6_channel=0_stream=0&onvif=0.sdp?real_stream"
	if got != want {
		t.Fatalf("uri = %q, want %q", got, want)
	}
}

func TestSOAPFaultIsReadableAndRedacted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/soap+xml; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><s:Fault><s:Code><s:Value>s:Sender</s:Value><s:Subcode><s:Value>ter:NotAuthorized</s:Value></s:Subcode></s:Code><s:Reason><s:Text xml:lang="en">Sender not Authorized, password `+testPass+`</s:Text></s:Reason></s:Fault></s:Body></s:Envelope>`)
	}))
	defer srv.Close()

	_, err := newTestClient(t, srv, testUser, testPass).GetDeviceInformation(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "Sender not Authorized") {
		t.Fatalf("error = %q, want fault reason", msg)
	}
	if strings.Contains(msg, testPass) {
		t.Fatalf("error leaks password: %q", msg)
	}
	if !strings.Contains(msg, "***") {
		t.Fatalf("error should contain redaction marker: %q", msg)
	}
}

func TestGetServicesIsCached(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.Trim(r.Header.Get("SOAPAction"), `"`) {
		case nsDevice + "/GetServices":
			calls++
			io.WriteString(w, servicesBody(r.Host))
		case nsMedia + "/GetProfiles":
			io.WriteString(w, soapWrap(`<trt:GetProfilesResponse><trt:Profiles token="000"><tt:Name>main</tt:Name></trt:Profiles></trt:GetProfilesResponse>`))
		default:
			http.Error(w, "unexpected", 500)
		}
	}))
	defer srv.Close()

	c := newTestClient(t, srv, testUser, testPass)
	for i := 0; i < 2; i++ {
		if _, err := c.GetProfiles(context.Background()); err != nil {
			t.Fatalf("GetProfiles #%d: %v", i, err)
		}
	}
	if calls != 1 {
		t.Fatalf("GetServices called %d times, want 1", calls)
	}
}

func TestProfileXMLWithoutNamespace(t *testing.T) {
	// Guards the encoding/xml path against accidental namespace changes.
	var resp profilesResponse
	data := []byte(`<Envelope><Body><GetProfilesResponse><Profiles token="000"><Name>x</Name></Profiles></GetProfilesResponse></Body></Envelope>`)
	if err := xml.Unmarshal(data, &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Body.Response.Profiles) != 1 || resp.Body.Response.Profiles[0].Token != "000" {
		t.Fatalf("unexpected parse: %+v", resp)
	}
}

func ExampleClient_GetDeviceInformation() {
	fmt.Println("see TestGetDeviceInformation")
	// Output: see TestGetDeviceInformation
}
