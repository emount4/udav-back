package httpapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestConcurrentRoomJoin(t *testing.T) {
	baseURL := strings.TrimRight(os.Getenv("UDAV_ROOMS_TEST_URL"), "/")
	if baseURL == "" {
		t.Skip("set UDAV_ROOMS_TEST_URL to a running API with guest auth")
	}
	client := &http.Client{Timeout: 10 * time.Second}
	type payload struct {
		UserID      string   `json:"userId"`
		AccessToken string   `json:"accessToken"`
		ID          string   `json:"id"`
		Code        string   `json:"code"`
		PlayerIDs   []string `json:"playerIds"`
	}
	request := func(method, path, body, token, key string) (int, payload, error) {
		req, err := http.NewRequestWithContext(t.Context(), method, baseURL+path, bytes.NewBufferString(body))
		if err != nil {
			return 0, payload{}, err
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, payload{}, err
		}
		defer resp.Body.Close()
		var result payload
		err = json.NewDecoder(resp.Body).Decode(&result)
		return resp.StatusCode, result, err
	}
	guests := make([]payload, 3)
	for i := range guests {
		status, guest, err := request("POST", "/v1/auth/guest", `{"client":"android"}`, "", uuid.NewString())
		if err != nil || status != 201 || guest.AccessToken == "" {
			t.Fatalf("guest %d: status %d, error %v", i, status, err)
		}
		guests[i] = guest
	}
	status, room, err := request("POST", "/v1/demo/rooms", "", guests[0].AccessToken, "")
	if err != nil || status != 201 || room.Code == "" {
		t.Fatalf("create: status %d, error %v", status, err)
	}
	body := `{"code":"` + room.Code + `"}`
	type attempt struct {
		status int
		err    error
	}
	results := make([]attempt, 2)
	start := make(chan struct{})
	var pending sync.WaitGroup
	for i := range results {
		pending.Go(func() {
			<-start
			status, _, err := request("POST", "/v1/demo/rooms/join", body, guests[i+1].AccessToken, "")
			results[i] = attempt{status, err}
		})
	}
	close(start)
	pending.Wait()
	winner := -1
	for i, result := range results {
		if result.err != nil || (result.status != 200 && result.status != 409) {
			t.Fatalf("join: status %d, error %v", result.status, result.err)
		}
		if result.status == 200 {
			if winner != -1 {
				t.Fatal("both guests joined")
			}
			winner = i + 1
		}
	}
	if winner == -1 {
		t.Fatal("no guest joined")
	}
	status, joined, err := request("POST", "/v1/demo/rooms/join", body, guests[winner].AccessToken, "")
	if err != nil || status != 200 || joined.ID != room.ID || len(joined.PlayerIDs) != 2 ||
		joined.PlayerIDs[0] != guests[0].UserID || joined.PlayerIDs[1] != guests[winner].UserID {
		t.Fatalf("repeat: status %d, room %s, players %v, error %v", status, joined.ID, joined.PlayerIDs, err)
	}
}
