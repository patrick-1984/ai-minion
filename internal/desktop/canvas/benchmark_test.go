package canvas

import (
	"bytes"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func BenchmarkCanvasLoopback(b *testing.B) {
	for _, workload := range []string{"initial_desktop", "idle", "typing", "focused_typing", "busy_scene"} {
		b.Run(workload, func(b *testing.B) {
			can := New(testDesktopID)
			b.Cleanup(can.Close)
			frame := sampleFrame(image.Rect(0, 0, 1440, 900))
			for y := 30; y < 880; y += 24 {
				for x := 30; x < 1280; x += 16 {
					// Approximate the sparse high-contrast shapes of editor text.
					if (x+y)%11 < 6 {
						fill(frame, image.Rect(x, y, x+12, y+3), lime)
						fill(frame, image.Rect(x, y, x+3, y+15), lime)
					}
				}
			}
			var noisy [2]*image.RGBA
			if workload == "busy_scene" {
				noisy[0] = noisyFrame(1440, 900, 2)
				noisy[1] = noisyFrame(1440, 900, 3)
			}
			can.Paint(frame, frame.Rect)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var args ops.RDPObserveArgs
				if json.NewDecoder(r.Body).Decode(&args) != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				result, err := can.Observe(r.Context(), args)
				if err != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if err := json.NewEncoder(w).Encode(result); err != nil {
					b.Error(err)
				}
			}))
			b.Cleanup(server.Close)

			args := ops.RDPObserveArgs{DesktopID: testDesktopID}
			if workload == "focused_typing" {
				args.X, args.Y, args.Width, args.Height = 120, 90, 450, 260
			}
			request := func() (int, int, ops.RDPObserveResult) {
				body, err := json.Marshal(args)
				if err != nil {
					b.Fatal(err)
				}
				response, err := server.Client().Post(server.URL, "application/json", bytes.NewReader(body))
				if err != nil {
					b.Fatal(err)
				}
				data, readErr := io.ReadAll(response.Body)
				closeErr := response.Body.Close()
				if readErr != nil || closeErr != nil || response.StatusCode != http.StatusOK {
					b.Fatalf("loopback response %d read=%v close=%v", response.StatusCode, readErr, closeErr)
				}
				var result ops.RDPObserveResult
				if err := json.Unmarshal(data, &result); err != nil {
					b.Fatal(err)
				}
				return len(data), len(result.Image), result
			}

			_, _, first := request()
			if !first.Keyframe || first.Image == "" {
				b.Fatal("loopback server did not deliver an initial image")
			}
			if workload != "initial_desktop" {
				args = cursor(args, first)
			}
			var bodyBytes, imageBytes int64
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				switch workload {
				case "typing", "focused_typing":
					patch := image.Rect(130, 120, 146, 141)
					value := rose
					if i%2 == 0 {
						value = lime
					}
					fill(frame, patch, value)
					can.Paint(frame, patch)
				case "busy_scene":
					scene := noisy[i%2]
					can.Paint(scene, scene.Rect)
				}
				bodyLen, imageLen, result := request()
				if workload != "initial_desktop" {
					args = cursor(args, result)
				}
				bodyBytes += int64(bodyLen)
				imageBytes += int64(imageLen)
			}
			b.ReportMetric(float64(bodyBytes)/float64(b.N), "response-body-B/op")
			b.ReportMetric(float64(imageBytes)/float64(b.N), "base64-image-B/op")
		})
	}
}
