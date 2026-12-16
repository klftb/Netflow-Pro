package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"flow-analytics-backend/internal/auth"
	"flow-analytics-backend/internal/librenms"
	"flow-analytics-backend/internal/middleware"
	"flow-analytics-backend/internal/model"
	"flow-analytics-backend/internal/netbox"

	"github.com/gin-gonic/gin"
)

func setupSecurityTestRouter(t *testing.T) (*gin.Engine, *librenms.Client, *netbox.Client, *auth.LDAPClient, string, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	auth.ResetJWTSecretForTest()
	t.Cleanup(auth.ResetJWTSecretForTest)
	t.Setenv("JWT_SECRET", "controller-test-jwt-secret-key-minimum-32-chars")
	auth.InitJWTSecret()

	libre := librenms.NewClient("http://librenms.example.com/api/v0", "real-libre-secret-token")
	nb := netbox.NewClient("http://netbox.example.com/api", "real-netbox-secret-token")
	ldapCli := auth.NewLDAPClient(&model.LdapSettings{
		Enabled:      true,
		URL:          "ldap://ad.example.com:389",
		BaseDN:       "DC=example,DC=com",
		BindDN:       "CN=reader,DC=example,DC=com",
		BindPassword: "real-ldap-bind-password",
		UserFilter:   "(&(objectClass=user)(sAMAccountName=%s))",
		DefaultRole:  "viewer",
	})

	r := gin.New()
	r.Use(middleware.JWTAuthMiddleware())
	ctrl := NewConfigController(nil, nil, libre, nil, nb, ldapCli, nil, nil, nil)
	ctrl.RegisterRoutes(r)

	adminTok, _, err := auth.GenerateToken(&model.SystemUser{Username: "admin", Role: "admin", AuthType: "local"})
	if err != nil {
		t.Fatalf("failed to generate admin token: %v", err)
	}
	viewerTok, _, err := auth.GenerateToken(&model.SystemUser{Username: "viewer1", Role: "viewer", AuthType: "local"})
	if err != nil {
		t.Fatalf("failed to generate viewer token: %v", err)
	}
	return r, libre, nb, ldapCli, adminTok, viewerTok
}

func TestRBAC_ViewerBlockedFromAdminRoutes(t *testing.T) {
	r, _, _, _, adminTok, viewerTok := setupSecurityTestRouter(t)

	// Read-only non-sensitive info remains accessible to viewer
	reqRO := httptest.NewRequest(http.MethodGet, "/api/v1/config/system-info", nil)
	reqRO.Header.Set("Authorization", "Bearer "+viewerTok)
	wRO := httptest.NewRecorder()
	r.ServeHTTP(wRO, reqRO)
	if wRO.Code != http.StatusOK {
		t.Fatalf("expected viewer GET /system-info 200, got %d", wRO.Code)
	}

	adminCases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/config/api-settings"},
		{http.MethodPost, "/api/v1/config/api-settings"},
		{http.MethodGet, "/api/v1/config/users"},
		{http.MethodPost, "/api/v1/config/users"},
		{http.MethodDelete, "/api/v1/config/users/viewer1"},
		{http.MethodGet, "/api/v1/config/export"},
		{http.MethodPost, "/api/v1/config/import"},
		{http.MethodPost, "/api/v1/config/system/services/restart"},
		{http.MethodPost, "/api/v1/system/services/restart"},
		{http.MethodPost, "/api/v1/system/inspect"},
		{http.MethodPost, "/api/v1/config/librenms/test"},
		{http.MethodPost, "/api/v1/config/business-groups"},
		{http.MethodDelete, "/api/v1/config/ip-hosts/192.0.2.1"},
	}

	for _, tc := range adminCases {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString("{}"))
		req.Header.Set("Authorization", "Bearer "+viewerTok)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("viewer %s %s expected 403 Forbidden, got %d (%s)", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	// Admin reaches /api-settings without 403
	reqAdmin := httptest.NewRequest(http.MethodGet, "/api/v1/config/api-settings", nil)
	reqAdmin.Header.Set("Authorization", "Bearer "+adminTok)
	wAdmin := httptest.NewRecorder()
	r.ServeHTTP(wAdmin, reqAdmin)
	if wAdmin.Code != http.StatusOK {
		t.Fatalf("expected admin GET /api-settings 200, got %d", wAdmin.Code)
	}
}

func TestApiSettings_SecretMaskingAndPreserve(t *testing.T) {
	r, libre, nb, ldapCli, adminTok, _ := setupSecurityTestRouter(t)

	// 1. GET /api-settings must mask secrets
	reqGet := httptest.NewRequest(http.MethodGet, "/api/v1/config/api-settings", nil)
	reqGet.Header.Set("Authorization", "Bearer "+adminTok)
	wGet := httptest.NewRecorder()
	r.ServeHTTP(wGet, reqGet)
	if wGet.Code != http.StatusOK {
		t.Fatalf("GET /api-settings status = %d", wGet.Code)
	}

	var getEnv struct {
		Code int               `json:"code"`
		Data model.ApiSettings `json:"data"`
	}
	if err := json.Unmarshal(wGet.Body.Bytes(), &getEnv); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if getEnv.Data.LibreNMSToken != SecretMask || getEnv.Data.NetBoxToken != SecretMask || getEnv.Data.LdapBindPassword != SecretMask {
		t.Fatalf("expected masked tokens in GetApiSettings, got %+v", getEnv.Data)
	}

	// 2. Saving with SecretMask must preserve existing credentials in memory/DB and return masked payload
	savePayload := getEnv.Data
	savePayload.NetBoxURL = "http://netbox-new.example.com/api"
	body, _ := json.Marshal(savePayload)
	reqSave := httptest.NewRequest(http.MethodPost, "/api/v1/config/api-settings", bytes.NewReader(body))
	reqSave.Header.Set("Authorization", "Bearer "+adminTok)
	reqSave.Header.Set("Content-Type", "application/json")
	wSave := httptest.NewRecorder()
	r.ServeHTTP(wSave, reqSave)
	if wSave.Code != http.StatusOK {
		t.Fatalf("POST /api-settings status = %d (%s)", wSave.Code, wSave.Body.String())
	}

	_, gotLibreTok := libre.GetConfig()
	_, gotNbTok := nb.GetConfig()
	gotLdapCfg := ldapCli.GetConfig()
	if gotLibreTok != "real-libre-secret-token" || gotNbTok != "real-netbox-secret-token" || gotLdapCfg.BindPassword != "real-ldap-bind-password" {
		t.Fatalf("expected stored secrets preserved when saving masked fields, got libre=%q nb=%q ldap=%q", gotLibreTok, gotNbTok, gotLdapCfg.BindPassword)
	}

	// 3. TestLibreNMS with a changed target URL and masked token must be rejected to prevent secret exfiltration
	evilBody := `{"url":"http://attacker.example.com/api/v0","token":"********"}`
	reqTest := httptest.NewRequest(http.MethodPost, "/api/v1/config/librenms/test", bytes.NewBufferString(evilBody))
	reqTest.Header.Set("Authorization", "Bearer "+adminTok)
	reqTest.Header.Set("Content-Type", "application/json")
	wTest := httptest.NewRecorder()
	r.ServeHTTP(wTest, reqTest)
	if wTest.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting masked token sent to altered URL, got %d (%s)", wTest.Code, wTest.Body.String())
	}
}
