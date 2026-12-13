// Command testlogin is a local dev tool, not part of the API: mobile
// and web clients don't exist yet, so there's no other way to produce
// a real Firebase ID token to exercise POST /auth/login end-to-end.
// It creates (or signs in) a test user directly against Firebase's
// Identity Toolkit REST API using FIREBASE_WEB_API_KEY — a plain HTTP
// call, no SDK or app needed — then logs that user in against this
// backend's own /auth/login, so the login code path (ADR-0029) is
// exercised for real instead of bypassed.
//
// Usage:
//
//	FIREBASE_WEB_API_KEY=... go run ./cmd/devtools/testlogin [-email e] [-password p] [-device-id id]
//
// Prints the backend's access_token and refresh_token on success.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
)

const identityToolkitBase = "https://identitytoolkit.googleapis.com/v1/accounts"

func main() {
	email := flag.String("email", "dev-tester@nodora.test", "Firebase test user email")
	password := flag.String("password", "DevTester123!", "Firebase test user password")
	deviceID := flag.String("device-id", "devtools-cli", "device_id sent to POST /auth/login")
	flag.Parse()

	apiKey := os.Getenv("FIREBASE_WEB_API_KEY")
	if apiKey == "" {
		fmt.Fprintln(os.Stderr, "FIREBASE_WEB_API_KEY is not set (see .env)")
		os.Exit(1)
	}
	apiBaseURL := os.Getenv("API_BASE_URL")
	if apiBaseURL == "" {
		apiBaseURL = "http://localhost:8080"
	}

	idToken, uid, err := signUpOrSignIn(apiKey, *email, *password)
	if err != nil {
		fmt.Fprintln(os.Stderr, "firebase sign-up/sign-in failed:", err)
		os.Exit(1)
	}
	fmt.Printf("firebase_uid=%s email=%s\n", uid, *email)

	accessToken, refreshToken, err := login(apiBaseURL, idToken, *deviceID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "POST /auth/login failed:", err)
		os.Exit(1)
	}
	fmt.Printf("access_token=%s\n", accessToken)
	fmt.Printf("refresh_token=%s\n", refreshToken)
}

type identityToolkitRequest struct {
	Email             string `json:"email"`
	Password          string `json:"password"`
	ReturnSecureToken bool   `json:"returnSecureToken"`
}

type identityToolkitResponse struct {
	IDToken string `json:"idToken"`
	LocalID string `json:"localId"`
	Error   *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// signUpOrSignIn tries accounts:signUp first (first run for this
// email), and falls back to accounts:signInWithPassword when Firebase
// reports the email is already registered (every later run).
func signUpOrSignIn(apiKey, email, password string) (idToken, uid string, err error) {
	idToken, uid, err = identityToolkitCall(apiKey, "signUp", email, password)
	if err == nil {
		return idToken, uid, nil
	}
	if err.Error() != "EMAIL_EXISTS" {
		return "", "", err
	}
	return identityToolkitCall(apiKey, "signInWithPassword", email, password)
}

func identityToolkitCall(apiKey, action, email, password string) (idToken, uid string, err error) {
	body, err := json.Marshal(identityToolkitRequest{Email: email, Password: password, ReturnSecureToken: true})
	if err != nil {
		return "", "", err
	}
	url := fmt.Sprintf("%s:%s?key=%s", identityToolkitBase, action, apiKey)
	resp, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", err
	}
	var out identityToolkitResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		return "", "", fmt.Errorf("decoding identity toolkit response: %w (body: %s)", err, respBody)
	}
	if out.Error != nil {
		return "", "", errors.New(out.Error.Message)
	}
	return out.IDToken, out.LocalID, nil
}

type loginRequest struct {
	IDToken    string `json:"id_token"`
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	Platform   string `json:"platform"`
}

type loginResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

func login(apiBaseURL, idToken, deviceID string) (accessToken, refreshToken string, err error) {
	body, err := json.Marshal(loginRequest{
		IDToken: idToken, DeviceID: deviceID, DeviceName: "devtools-cli", Platform: "devtools",
	})
	if err != nil {
		return "", "", err
	}
	resp, err := http.Post(apiBaseURL+"/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("status %d: %s", resp.StatusCode, respBody)
	}
	var out loginResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		return "", "", fmt.Errorf("decoding login response: %w (body: %s)", err, respBody)
	}
	return out.AccessToken, out.RefreshToken, nil
}
