// Command feed runs a local relay and posts a synthetic, sweeping live
// telemetry feed to it, so the desktop app's live view and operating-point
// overlay can be exercised indoors without a vehicle or adapter. It is a
// development stand-in for the mobile/CLI uploader, not production code.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/freebeamer/core/pkg/telemetry"
	"github.com/freebeamer/relay/relay"
)

type channel struct {
	name     string
	min, max float64
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func parseChannels(spec string) ([]channel, error) {
	var out []channel
	for _, part := range strings.Split(spec, ",") {
		fields := strings.Split(strings.TrimSpace(part), ":")
		if len(fields) != 3 {
			return nil, fmt.Errorf("channel %q must be NAME:MIN:MAX", part)
		}
		lo, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return nil, err
		}
		hi, err := strconv.ParseFloat(fields[2], 64)
		if err != nil {
			return nil, err
		}
		out = append(out, channel{name: fields[0], min: lo, max: hi})
	}
	return out, nil
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8088", "relay listen address")
	adminToken := flag.String("admin-token", "dev-admin-token", "admin token the desktop live view authenticates with")
	dbPath := flag.String("db", "", "SQLite path (default: a temp file)")
	channelsSpec := flag.String("channels", "RPM:800:6500,LOAD:0:100", "comma-separated NAME:MIN:MAX channels to sweep")
	hz := flag.Float64("hz", 5, "samples per second")
	period := flag.Duration("sweep-period", 20*time.Second, "time for one full min->max->min sweep")
	deviceID := flag.String("device-id", "bench-feed", "synthetic device id")
	seconds := flag.Int("seconds", 0, "run for N seconds then exit (0 = run until interrupted)")
	sessionID := flag.String("session-id", "", "telemetry session ID to send under, e.g. a vehicles live session's telemetry_session.id (default: a new random one)")
	vehicleLabel := flag.String("vehicle-label", "", "vehicle claim label to send with the session")
	flag.Parse()

	channels, err := parseChannels(*channelsSpec)
	if err != nil {
		log.Fatalf("channels: %v", err)
	}

	path := *dbPath
	if path == "" {
		f, err := os.CreateTemp("", "freebeamer-feed-*.sqlite")
		if err != nil {
			log.Fatal(err)
		}
		f.Close()
		path = f.Name()
	}
	store, err := relay.NewSQLiteStore(path)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	const pairingToken = "feed-pairing-token"
	const sessionToken = "feed-session-token"
	expires := time.Now().Add(24 * time.Hour)
	if _, err := store.CreatePairingLink(ctx, hashToken(pairingToken), "bench feed", expires); err != nil {
		log.Fatalf("pairing link: %v", err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := store.ConsumePairingLink(ctx, hashToken(pairingToken), "feed-client", pub); err != nil {
		log.Fatalf("consume pairing: %v", err)
	}
	if _, err := store.CreateDeviceSession(ctx, hashToken(sessionToken), "feed-client", expires); err != nil {
		log.Fatalf("device session: %v", err)
	}

	server, err := relay.NewServer(*addr, relay.Config{Store: store, AdminToken: *adminToken})
	if err != nil {
		log.Fatalf("server: %v", err)
	}
	httpServer := &http.Server{Addr: *addr, Handler: server.Handler()}
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()
	time.Sleep(200 * time.Millisecond)

	names := make([]string, len(channels))
	for i, c := range channels {
		names[i] = c.name
	}
	fmt.Printf("\n=== synthetic live feed running ===\n")
	fmt.Printf("relay URL:    http://%s\n", *addr)
	fmt.Printf("admin token:  %s   (enter this in the desktop garage/live connection)\n", *adminToken)
	fmt.Printf("device:       %s\n", *deviceID)
	fmt.Printf("channels:     %s   (bind your map axes to these channel IDs)\n", strings.Join(names, ", "))
	fmt.Printf("rate:         %.1f Hz, %s sweep\n\n", *hz, *period)

	session, err := telemetry.NewSession()
	if err != nil {
		log.Fatal(err)
	}
	if *sessionID != "" {
		session.ID = *sessionID
	}
	if *vehicleLabel != "" {
		session.Vehicle = &telemetry.VehicleClaim{Label: *vehicleLabel}
	}
	fmt.Printf("session:      %s\n", session.ID)

	interval := time.Duration(float64(time.Second) / *hz)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	start := time.Now()
	var seq uint64
	posted, accepted := 0, 0
	client := &http.Client{Timeout: 5 * time.Second}

	for now := range ticker.C {
		elapsed := now.Sub(start).Seconds()
		values := make(map[string]float64, len(channels))
		for i, c := range channels {
			// Each channel is phase-shifted so the operating point traces a
			// path across the map rather than moving along a diagonal.
			phase := float64(i) * math.Pi / 2
			frac := 0.5 * (1 + math.Sin(2*math.Pi*elapsed/period.Seconds()+phase))
			values[c.name] = c.min + (c.max-c.min)*frac
		}
		s := seq
		sample := telemetry.Sample{
			Version:   telemetry.ContractVersion,
			Session:   &session,
			Sequence:  &s,
			DeviceID:  *deviceID,
			Timestamp: now.UTC(),
			Values:    values,
		}
		body, _ := json.Marshal(sample)
		req, _ := http.NewRequest(http.MethodPost, "http://"+*addr+"/v1/telemetry", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+sessionToken)
		resp, err := client.Do(req)
		posted++
		if err != nil {
			log.Printf("post seq=%d: %v", seq, err)
		} else {
			if resp.StatusCode == http.StatusAccepted {
				accepted++
			} else {
				log.Printf("post seq=%d: status %d", seq, resp.StatusCode)
			}
			resp.Body.Close()
		}
		if seq%uint64(math.Max(1, *hz)) == 0 {
			parts := make([]string, len(channels))
			for i, c := range channels {
				parts[i] = fmt.Sprintf("%s=%.1f", c.name, values[c.name])
			}
			fmt.Printf("seq=%-4d %s  (accepted %d/%d)\n", seq, strings.Join(parts, " "), accepted, posted)
		}
		seq++
		if *seconds > 0 && elapsed >= float64(*seconds) {
			break
		}
	}
	fmt.Printf("\ndone: %d posted, %d accepted (202)\n", posted, accepted)
}
