package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestBattleWriteReplay(t *testing.T) {
	baseURL := strings.TrimRight(os.Getenv("UDAV_ROOMS_TEST_URL"), "/")
	if baseURL == "" {
		t.Skip("set UDAV_ROOMS_TEST_URL to a running API with guest auth")
	}
	client := &http.Client{Timeout: 10 * time.Second}
	type reply struct {
		status int
		body   []byte
		err    error
	}
	call := func(path, body, token, key string) reply {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+path, strings.NewReader(body))
		if err != nil {
			return reply{err: err}
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		res, err := client.Do(req)
		if err != nil {
			return reply{err: err}
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		return reply{status: res.StatusCode, body: data, err: err}
	}
	requireStatus := func(got reply, status int) {
		t.Helper()
		if got.err != nil || got.status != status {
			t.Fatalf("wanted HTTP %d, got %d, request error %v", status, got.status, got.err)
		}
	}
	guest := func() string {
		t.Helper()
		out := call("/v1/auth/guest", `{"client":"android"}`, "", uuid.NewString())
		requireStatus(out, http.StatusCreated)
		var session struct {
			Token string `json:"accessToken"`
		}
		if err := json.Unmarshal(out.body, &session); err != nil || session.Token == "" {
			t.Fatal("guest response has no access token")
		}
		return session.Token
	}
	type battle struct {
		ID           string   `json:"battleId"`
		Code         string   `json:"code"`
		ExpiresAt    string   `json:"expiresAt"`
		PlayerIDs    []string `json:"playerIds"`
		Capacity     int      `json:"capacity"`
		RulesVersion int      `json:"rulesVersion"`
	}
	decodeBattle := func(out reply) battle {
		t.Helper()
		var data battle
		if err := json.Unmarshal(out.body, &data); err != nil || data.ID == "" || data.Code == "" {
			t.Fatalf("invalid battle response: %v", err)
		}
		return data
	}
	const create = "/v1/battle-codes"
	const join = "/v1/battle-codes/join"
	const shake = `{"game":"shake"}`
	host, participant := guest(), guest()
	key := uuid.NewString()
	start := make(chan struct{})
	results := make(chan reply, 2)
	for range 2 {
		go func() {
			<-start
			results <- call(create, shake, host, key)
		}()
	}
	close(start)
	a, b := <-results, <-results
	requireStatus(a, http.StatusCreated)
	requireStatus(b, http.StatusCreated)
	if !bytes.Equal(a.body, b.body) {
		t.Fatal("concurrent request returned a different response")
	}
	room := decodeBattle(a)
	if room.Capacity != 2 || room.RulesVersion != 2 {
		t.Fatalf("default shake room must still use the duel rules: %+v", room)
	}
	if !regexp.MustCompile(`\.\d{3}Z$`).MatchString(room.ExpiresAt) {
		t.Fatalf("expected UTC milliseconds, got %q", room.ExpiresAt)
	}
	conflict := call(create, `{"game":"memory"}`, host, key)
	requireStatus(conflict, http.StatusConflict)
	if !bytes.Contains(conflict.body, []byte(`"code":"IDEMPOTENCY_CONFLICT"`)) {
		t.Fatal("expected IDEMPOTENCY_CONFLICT error")
	}
	other := call(create, shake, participant, key)
	requireStatus(other, http.StatusCreated)
	if decodeBattle(other).ID == room.ID {
		t.Fatal("replay leaked across users")
	}
	// Тот же ключ в другом маршруте имеет собственный результат.
	joinBody := fmt.Sprintf(`{"code":%q}`, room.Code)
	requireStatus(call(join, joinBody, host, key), http.StatusOK)
	joined := call(join, joinBody, participant, key)
	requireStatus(joined, http.StatusOK)
	if len(decodeBattle(joined).PlayerIDs) != 2 {
		t.Fatal("join did not reserve the second seat")
	}
	normalized := fmt.Sprintf(`{"code":%q}`, " "+strings.ToLower(room.Code)+" ")
	replayedJoin := call(join, normalized, participant, key)
	requireStatus(replayedJoin, http.StatusOK)
	if !bytes.Equal(joined.body, replayedJoin.body) {
		t.Fatal("equivalent normalized join did not replay its answer")
	}
	replayedCreate := call(create, shake, host, key)
	requireStatus(replayedCreate, http.StatusCreated)
	if !bytes.Equal(a.body, replayedCreate.body) {
		t.Fatal("replayed create read the new roster instead of returning the original response")
	}
	explicitDuel := call(create, `{"game":"shake","capacity":2}`, host, key)
	requireStatus(explicitDuel, http.StatusCreated)
	if !bytes.Equal(a.body, explicitDuel.body) {
		t.Fatal("explicit default capacity did not replay the existing duel")
	}
	groupKey := uuid.NewString()
	group := call(create, `{"game":"shake","capacity":4}`, host, groupKey)
	requireStatus(group, http.StatusCreated)
	if got := decodeBattle(group); got.Capacity != 4 || got.RulesVersion != 3 {
		t.Fatalf("group should use the group rules: %+v", got)
	}
	changedCapacity := call(create, `{"game":"shake","capacity":3}`, host, groupKey)
	requireStatus(changedCapacity, http.StatusConflict)
	if !bytes.Contains(changedCapacity.body, []byte(`"code":"IDEMPOTENCY_CONFLICT"`)) {
		t.Fatal("capacity change with the same key must be rejected")
	}
	for _, game := range []string{"reaction", "memory"} {
		duel := call(create, fmt.Sprintf(`{"game":%q}`, game), host, "")
		requireStatus(duel, http.StatusCreated)
		if got := decodeBattle(duel); got.Capacity != 2 || got.RulesVersion != 1 {
			t.Fatalf("%s must keep its duel contract: %+v", game, got)
		}
		for _, capacity := range []int{3, 4} {
			group := call(create, fmt.Sprintf(`{"game":%q,"capacity":%d}`, game, capacity), host, "")
			requireStatus(group, http.StatusCreated)
			if got := decodeBattle(group); got.Capacity != capacity || got.RulesVersion != 2 {
				t.Fatalf("%s must use group rules for %d seats: %+v", game, capacity, got)
			}
		}
	}
	for _, invalid := range []string{
		`{"game":"shake","capacity":null}`, `{"game":"shake","capacity":5}`,
		`{"game":"reaction","capacity":5}`, `{"game":"memory","capacity":1}`,
	} {
		response := call(create, invalid, host, "")
		requireStatus(response, http.StatusBadRequest)
		if !bytes.Contains(response.body, []byte(`"code":"INVALID_ROOM_CAPACITY"`)) {
			t.Fatalf("expected capacity error for %s", invalid)
		}
	}
	rollbackKey := uuid.NewString()
	requireStatus(call(create, `{"game":"missing"}`, host, rollbackKey), http.StatusBadRequest)
	requireStatus(call(create, shake, host, rollbackKey), http.StatusCreated)
	requireStatus(call(create, shake, host, "bad-key"), http.StatusBadRequest)
	requireStatus(call(create, shake, host, ""), http.StatusCreated)

	// Разные запросы без ключей спорят за последнее место одной комнаты.
	openRoom := decodeBattle(other)
	openCode := fmt.Sprintf(`{"code":%q}`, openRoom.Code)
	contenders := [2]string{host, guest()}
	start = make(chan struct{})
	for _, token := range contenders {
		go func() {
			<-start
			results <- call(join, openCode, token, "")
		}()
	}
	close(start)
	wins, full := 0, 0
	for range contenders {
		out := <-results
		switch {
		case out.err == nil && out.status == http.StatusOK:
			joined := decodeBattle(out)
			if joined.ID != openRoom.ID || len(joined.PlayerIDs) != 2 {
				t.Fatalf("invalid room roster after concurrent join: %+v", joined)
			}
			wins++
		case out.err == nil && out.status == http.StatusConflict && bytes.Contains(out.body, []byte(`"code":"ROOM_FULL"`)):
			full++
		default:
			t.Fatalf("unexpected concurrent join: HTTP %d, error %v, body %s", out.status, out.err, out.body)
		}
	}
	if wins != 1 || full != 1 {
		t.Fatalf("one last place must yield one success and one rejection: %d successes, %d rejections", wins, full)
	}
}
