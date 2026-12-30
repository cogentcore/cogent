// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"runtime"
	"testing"
	"weak"

	"cogentcore.org/cogent/web/script"
	"cogentcore.org/core/core"
	"github.com/stretchr/testify/assert"
)

// TestClosedTabStops tests that closing a tab stops the scripts of its
// page, which kept running, with all of the page in memory.
func TestClosedTabStops(t *testing.T) {
	b := core.NewBody()
	br := NewBrowser(b)
	br.NewTab("")
	core.RenderImage(b, func() {
		// (in a function, so that no variable of the test holds the page)
		open := func() weak.Pointer[script.Engine] {
			b.AsyncLock()
			pg := br.NewTab("")
			pg.Context.GetURL = getPages(map[string]string{
				"/": `<html><body><p id="n">0</p><script>setInterval(() => { document.getElementById("n").textContent++ }, 5)</script></body></html>`,
			})
			pg.OpenURL("https://example.com/", nil)
			b.AsyncUnlock()
			settle(pg)
			b.AsyncLock()
			defer b.AsyncUnlock()
			if !assert.NotNil(t, pg.scripts) {
				return weak.Pointer[script.Engine]{}
			}
			assert.False(t, pg.scripts.engine.Closed())
			return weak.Make(pg.scripts.engine)
		}
		w := open()
		b.AsyncLock()
		br.Tabs.DeleteTabIndex(1)
		if e := w.Value(); e != nil {
			assert.True(t, e.Closed(), "the scripts of the closed tab")
		}
		b.AsyncUnlock()
		assert.True(t, eventually(func() bool {
			runtime.GC()
			return w.Value() == nil
		}), "the page of the closed tab is still in memory")
	})
}
