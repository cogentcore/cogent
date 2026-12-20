// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/htmlcore/htmlengine"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/states"
	"cogentcore.org/core/styles/units"
	"cogentcore.org/core/tree"
	"cogentcore.org/core/video"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// videoBoxes returns the boxes of the video elements of the page,
// by the id of their elements.
func videoBoxes(pg *Page) map[string]*htmlengine.VideoBox {
	boxes := map[string]*htmlengine.VideoBox{}
	pg.WalkDown(func(n tree.Node) bool {
		if box, ok := n.(*htmlengine.VideoBox); ok && htmlengine.VideoSourceOf(box) != "" {
			boxes[htmlengine.GetAttr(htmlengine.NodeOf(box), "id")] = box
		}
		return tree.Continue
	})
	return boxes
}

// colorful returns whether the given image has more than a few colors
// (a frame of the test video, not a blank image).
func colorful(img image.Image) bool {
	if r, ok := img.(*image.RGBA); img == nil || (ok && r == nil) {
		return false
	}
	colors := map[[4]uint32]bool{}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += max(1, b.Dy()/16) {
		for x := b.Min.X; x < b.Max.X; x += max(1, b.Dx()/16) {
			r, g, bl, a := img.At(x, y).RGBA()
			colors[[4]uint32{r, g, bl, a}] = true
		}
	}
	return len(colors) > 4
}

// TestPageVideo tests that the videos of a page play in the images of their
// elements: one with autoplay at once, and the other, which shows its
// first frame, once it is clicked; that the video is requested with the
// cookies and user agent of the page; and that the videos stop when
// another page is opened.
func TestPageVideo(t *testing.T) {
	var mu sync.Mutex
	var agents, cookies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "abc", Path: "/"})
			io.WriteString(w, `<html><body><video id="auto" autoplay muted loop width="320" src="/short.mp4"></video>
				<video id="click" muted><source src="/short.mp4" type="video/mp4">no video</video></body></html>`)
		case "/short.mp4":
			mu.Lock()
			agents = append(agents, r.UserAgent())
			cookies = append(cookies, r.Header.Get("Cookie"))
			mu.Unlock()
			http.ServeFile(w, r, "testdata/short.mp4")
		default:
			io.WriteString(w, `<html><body><p>another page</p></body></html>`)
		}
	}))
	defer srv.Close()

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(srv.URL+"/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		// the autoplay video shows its frames, at the width of its box
		var boxes map[string]*htmlengine.VideoBox
		require.True(t, eventually(func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			boxes = videoBoxes(pg)
			return len(boxes) == 2 && colorful(boxes["auto"].VideoFrame()) && colorful(boxes["click"].VideoFrame())
		}), "frames shown")
		b.AsyncLock()
		auto, click := pg.videos[htmlengine.NodeOf(boxes["auto"])], pg.videos[htmlengine.NodeOf(boxes["click"])]
		require.NotNil(t, auto)
		require.NotNil(t, click)
		assert.True(t, auto.playback.IsPlaying())
		assert.False(t, click.playback.IsPlaying(), "only its first frame")
		dp := boxes["auto"].Styles.UnitContext.Dots(units.UnitDp)
		assert.InDelta(t, 320*dp, boxes["auto"].Geom.Size.Actual.Content.X, 2)
		assert.InDelta(t, 240*dp, boxes["auto"].Geom.Size.Actual.Content.Y, 2, "of the aspect of the video")
		assert.InDelta(t, 64*dp, boxes["click"].Geom.Size.Actual.Content.X, 2, "of the size of the video")
		// the image fills the box (within the rounding of absolute sizes)
		bsz, isz := boxes["auto"].Geom.Size.Actual.Content, boxes["auto"].Image.Geom.Size.Actual.Total
		assert.InDelta(t, bsz.X, isz.X, 0.5, "the image fills the box")
		assert.InDelta(t, bsz.Y, isz.Y, 0.5, "the image fills the box")

		// the standard controls are over each video
		for _, id := range []string{"auto", "click"} {
			var c *video.Controls
			for _, k := range boxes[id].Children {
				if cc, ok := k.(*video.Controls); ok {
					c = cc
				}
			}
			require.NotNil(t, c, id)
			assert.True(t, c.IsShown() || id == "auto", id+": shown while it does not play")
		}

		// a click plays the other one, and pauses the first
		boxes["click"].Send(events.Click)
		boxes["auto"].Send(events.Click)
		b.AsyncUnlock()
		require.True(t, eventually(click.playback.IsPlaying), "plays on a click")
		assert.True(t, auto.playback.IsPaused(), "pauses on a click")

		// a page video is a player of the controls: it seeks and sets its volume
		click.Seek(500 * time.Millisecond)
		require.True(t, eventually(func() bool { return click.CurrentTime() >= 500*time.Millisecond }), "seeks")
		assert.InDelta(t, 1.0, click.Duration().Seconds(), 0.05)
		click.SetVolume(0.5)
		assert.Equal(t, float32(0.5), click.Volume())
		assert.True(t, click.IsMuted())
		click.SetMuted(false)
		assert.False(t, click.IsMuted())
		// skipping and stepping frames
		click.SkipBy(-200 * time.Millisecond)
		require.True(t, eventually(func() bool { return click.CurrentTime() < 500*time.Millisecond }), "skips back")
		click.StepFrame(1)
		require.True(t, eventually(click.playback.IsPaused), "a step pauses")
		click.StepFrame(-1)

		mu.Lock()
		require.NotEmpty(t, agents)
		assert.Equal(t, htmlengine.UserAgent, agents[0])
		assert.Contains(t, cookies[0], "session=abc") // (with those of other tests)
		mu.Unlock()

		// another page stops them
		b.AsyncLock() // (as the event loop does)
		pg.OpenURL(srv.URL+"/other", nil)
		b.AsyncUnlock()
		settle(pg)
		b.AsyncLock()
		assert.Empty(t, pg.videos)
		b.AsyncUnlock()
		assert.False(t, click.playback.IsPlaying())
	})
}

// TestPageVideoHLS tests that a script of a page plays an HLS video as the
// players of web pages (as video.js) do in Safari: canPlayType says that
// HLS can be played, so it sets the playlist (.m3u8) as the source of a
// video element and plays it, which the player of the page (FFmpeg) plays,
// sending the events of the playing to the element, whose state (paused,
// currentTime, duration) is that of the playing, and which it pauses.
func TestPageVideoHLS(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			io.WriteString(w, `<html><body><video id="v" muted style="width: 320px"></video><p id="log">none</p>
				<script>
					const v = document.getElementById("v");
					const log = [];
					for (const t of ["loadedmetadata", "play", "playing", "timeupdate", "pause", "ended"]) {
						v.addEventListener(t, () => {
							if (!log.includes(t)) log.push(t);
							document.getElementById("log").textContent = log.join(",");
						});
					}
					if (v.canPlayType("application/vnd.apple.mpegurl")) {
						v.src = "/hls/short.m3u8";
						v.play();
					} else {
						document.getElementById("log").textContent = "no hls";
					}
				</script></body></html>`)
			return
		}
		http.ServeFile(w, r, "testdata"+r.URL.Path)
	}))
	defer srv.Close()

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(srv.URL+"/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		// it plays, shown in the box of the element, with the events
		require.True(t, eventually(func() bool {
			return strings.Contains(pageTexts(b, pg), "loadedmetadata,play,playing,timeupdate")
		}), pageTexts(b, pg))
		require.True(t, eventually(func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			box := videoBoxes(pg)["v"]
			return box != nil && colorful(box.VideoFrame())
		}), "frames shown")

		// one controls bar, after the parts of the page were read again
		b.AsyncLock()
		bars := 0
		for _, k := range videoBoxes(pg)["v"].Children {
			if _, ok := k.(*video.Controls); ok {
				bars++
			}
		}
		b.AsyncUnlock()
		assert.Equal(t, 1, bars)

		// its state is that of the playing
		eval := func(src string) any {
			v, err := pg.scripts.engine.RunString(src)
			require.NoError(t, err)
			return v
		}
		assert.Equal(t, false, eval("v.paused"))
		assert.InDelta(t, 1.0, eval("v.duration"), 0.05)
		assert.Equal(t, int64(64), eval("v.videoWidth"))
		assert.Greater(t, eval("v.currentTime"), 0.0)

		// a script pauses it
		eval("v.pause()")
		assert.Equal(t, true, eval("v.paused"))
		b.AsyncLock()
		pv := pg.videos[htmlengine.NodeOf(videoBoxes(pg)["v"])]
		b.AsyncUnlock()
		require.True(t, eventually(func() bool { return !pv.IsPlaying() }), "paused")

		// played again to its end
		eval("v.play()")
		require.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "ended") }), pageTexts(b, pg))
		assert.Equal(t, true, eval("v.ended"))
	})
}

// TestPageVideoMSE tests that a script of a page plays a video with Media
// Source Extensions, as the players of web pages (as hls.js) do: it
// appends fragmented MP4 (of the video and of the audio, in pieces, as it
// fetches them) to the SourceBuffers of a MediaSource whose object URL is
// the source of the video, which the player of the page plays.
func TestPageVideoMSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			io.WriteString(w, `<html><body><video id="v" muted style="width: 320px"></video><p id="log">none</p>
				<script>
					const v = document.getElementById("v");
					const log = [];
					const add = t => { if (!log.includes(t)) log.push(t); document.getElementById("log").textContent = log.join(","); };
					for (const t of ["loadedmetadata", "play", "playing", "ended"]) v.addEventListener(t, () => add(t));
					const ms = new MediaSource();
					v.src = URL.createObjectURL(ms);
					ms.addEventListener("sourceopen", async () => {
						add("sourceopen");
						URL.revokeObjectURL(v.src);
						ms.duration = 1;
						const vb = ms.addSourceBuffer('video/mp4; codecs="avc1.64000a"');
						const ab = ms.addSourceBuffer('audio/mp4; codecs="mp4a.40.2"');
						const append = (sb, data) => new Promise(r => { sb.addEventListener("updateend", r, { once: true }); sb.appendBuffer(data); });
						const [vd, ad] = await Promise.all(["/frag-video.mp4", "/frag-audio.mp4"].map(u => fetch(u).then(r => r.arrayBuffer())));
						for (let i = 0; i < vd.byteLength; i += 1000) await append(vb, vd.slice(i, i + 1000));
						for (let i = 0; i < ad.byteLength; i += 1000) await append(ab, ad.slice(i, i + 1000));
						add("buffered " + v.buffered.length + " " + v.buffered.end(0).toFixed(1));
						ms.endOfStream();
						v.play();
					});
					if (!MediaSource.isTypeSupported('video/mp4; codecs="avc1.64000a"') || MediaSource.isTypeSupported('video/webm; codecs="vp9"')) add("bad types");
				</script></body></html>`)
			return
		}
		http.ServeFile(w, r, "testdata"+r.URL.Path)
	}))
	defer srv.Close()

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(srv.URL+"/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		require.True(t, eventually(func() bool {
			return strings.Contains(pageTexts(b, pg), "playing")
		}), pageTexts(b, pg))
		txt := pageTexts(b, pg)
		assert.Contains(t, txt, "sourceopen")
		assert.Contains(t, txt, "buffered 1 1.0")
		assert.NotContains(t, txt, "bad types")
		require.True(t, eventually(func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			box := videoBoxes(pg)["v"]
			return box != nil && colorful(box.VideoFrame())
		}), "frames shown")
		eval := func(src string) any {
			v, err := pg.scripts.engine.RunString(src)
			require.NoError(t, err)
			return v
		}
		assert.Equal(t, int64(64), eval("v.videoWidth"))
		assert.InDelta(t, 1.0, eval("v.duration"), 0.01)
		require.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "ended") }), pageTexts(b, pg))

		// a seek plays it from the time, of its fragments
		eval("v.currentTime = 0.5; v.play()")
		require.True(t, eventually(func() bool { return eval("v.currentTime").(float64) > 0.55 }), "plays from the seek")
	})
}

// TestPageVideoCovered tests that the frames of a playing video are not
// rendered while a dialog of the page covers it (as the dialog of a video
// of pexels.com over the playing videos of its search page), which they
// would paint over, while it plays, and that they are once it is gone.
// The dialog is opaque, which covers the video whether or not the scene
// renders it into its layer: a translucent one in the layer does not
// (the video is rendered under the layer, see core.WidgetBase.IsInvisible).
func TestPageVideoCovered(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/short.mp4":
			http.ServeFile(w, r, "testdata/short.mp4")
		default:
			io.WriteString(w, `<html><body><video id="v" autoplay muted loop width="320" src="/short.mp4"></video>
				<div id="dialog" style="position: fixed; inset: 0; background: rgb(0, 0, 0)"><p>dialog</p></div></body></html>`)
		}
	}))
	defer srv.Close()

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(srv.URL+"/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		var pv *pageVideo
		require.True(t, eventually(func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			if box := videoBoxes(pg)["v"]; box != nil {
				pv = pg.videos[htmlengine.NodeOf(box)]
			}
			return pv != nil && pv.playback != nil && pv.playback.IsPlaying()
		}), "playing")
		isCovered := func() bool {
			pv.mu.Lock()
			defer pv.mu.Unlock()
			return pv.covered
		}
		assert.True(t, eventually(isCovered), "covered by the dialog")

		// once the dialog is gone, its frames are rendered again
		b.AsyncLock()
		pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if htmlengine.NodeOf(cw) != nil && htmlengine.GetAttr(htmlengine.NodeOf(cw), "id") == "dialog" {
				cwb.SetState(false, states.Displayable)
				cwb.NeedsRender()
			}
			return tree.Continue
		})
		b.AsyncUnlock()
		assert.True(t, eventually(func() bool { return !isCovered() }), "not covered once the dialog is gone")
	})
}

// The frames of a video of a page are drawn in the window by the GPU
// (scaled to fit the box), under what is over the box in the page.
func TestPageVideoComposed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/short.mp4":
			http.ServeFile(w, r, "testdata/short.mp4")
		default:
			io.WriteString(w, `<html><body style="margin: 0"><div style="position: relative; width: 400px">
				<video id="v" autoplay muted loop style="width: 400px; height: 300px" src="/short.mp4"></video>
				<div style="position: absolute; left: 0; top: 0; width: 400px; height: 40px; background: rgb(255, 0, 0)"></div></div></body></html>`)
		}
	}))
	defer srv.Close()

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(srv.URL+"/", nil)
	var box image.Rectangle
	img := core.RenderImage(b, func() { settle(pg) }, func() {
		require.True(t, eventually(func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			vb := videoBoxes(pg)["v"]
			if vb == nil || !colorful(vb.VideoFrame()) {
				return false
			}
			box = vb.Geom.ContentBBox
			return true
		}), "frames shown")
	})
	require.NotNil(t, img)
	// the frame (of 64x48, scaled up) is in the box, under the red bar
	below := image.Rect(box.Min.X, box.Min.Y+box.Dy()/4, box.Max.X, box.Max.Y)
	assert.True(t, colorful(img.SubImage(below)), "the frame in the window")
	r, g, bl, _ := img.At(box.Min.X+box.Dx()/2, box.Min.Y+5).RGBA()
	assert.Equal(t, [3]uint32{0xffff, 0, 0}, [3]uint32{r, g, bl}, "the bar over the frame")
}

// The frames of a video that loops are shown after its first pass (they
// were black).
func TestPageVideoLoopFrames(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/short.mp4":
			http.ServeFile(w, r, "testdata/short.mp4")
		default:
			io.WriteString(w, `<html><body><video id="v" autoplay muted loop width="320" src="/short.mp4"></video></body></html>`)
		}
	}))
	defer srv.Close()

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(srv.URL+"/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		frame := func() *image.RGBA {
			b.AsyncLock()
			defer b.AsyncUnlock()
			if vb := videoBoxes(pg)["v"]; vb != nil {
				return vb.VideoFrame()
			}
			return nil
		}
		require.True(t, eventually(func() bool { return colorful(frame()) }), "frames shown")
		// (the video is 1s long: it is in its third pass)
		for i := range 25 {
			time.Sleep(100 * time.Millisecond)
			f := frame()
			assert.True(t, colorful(f), "frame %d: %v", i, f != nil)
		}
	})
}

// The video of a page in a frame is played by that page only: it was
// played by the page of the frame and by the page that it is in, as two
// videos in the same box, of which only one paused.
func TestPageVideoInFrame(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/short.mp4":
			http.ServeFile(w, r, "testdata/short.mp4")
		case "/frame":
			io.WriteString(w, `<html><body><video id="v" autoplay muted loop width="320" src="/short.mp4"></video></body></html>`)
		default:
			// (read again by its script, once the page of the frame is in it)
			io.WriteString(w, `<html><body><iframe src="/frame" width="400" height="300"></iframe><div id="d"></div>
				<script>setTimeout(() => { document.getElementById("d").innerHTML = "<p>read again</p>" }, 500)</script></body></html>`)
		}
	}))
	defer srv.Close()

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(srv.URL+"/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		videos := func() (top, framed int) {
			b.AsyncLock()
			defer b.AsyncUnlock()
			for _, fp := range pg.frames {
				framed += len(fp.videos)
			}
			return len(pg.videos), framed
		}
		require.True(t, eventually(func() bool { _, f := videos(); return f == 1 }), "played by the page of the frame")
		require.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "read again") }), "read again")
		time.Sleep(300 * time.Millisecond)
		top, framed := videos()
		assert.Equal(t, 0, top, "not by the page that it is in")
		assert.Equal(t, 1, framed)
	})
}
