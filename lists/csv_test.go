// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package lists

import (
	"bytes"
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"cogentcore.org/core/core"
	"cogentcore.org/lab/table"
	"cogentcore.org/lab/tensor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// csvItem returns a saved item with the given values, in JSON.
func csvItem(values map[string]any, items ...*Item) *Item {
	it := &Item{Values: map[string]json.RawMessage{}, Items: items}
	for k, v := range values {
		b, _ := json.Marshal(v)
		it.Values[k] = b
	}
	return it
}

func TestWriteCSV(t *testing.T) {
	lt := &ListType{Name: "Test", Fields: []*Field{
		{Name: "Task"},
		{Name: "Done", Type: Check},
		{Name: "Count", Type: Integer},
		{Name: "Hours", Type: Number},
		{Name: "Due", Type: Date},
		{Name: "At", Type: DateTime},
		{Name: "Took", Type: Duration},
		{Name: "Notes", Flags: detail},
	}}
	saved := []*Item{
		csvItem(map[string]any{"Task": "Produce"},
			csvItem(map[string]any{"Task": "Fruit"},
				csvItem(map[string]any{"Task": "Apples, red", "Done": true, "Count": 3, "Hours": 1.5,
					"Due": "2026-12-09T00:00:00Z", "At": "2026-12-09T14:30:00Z", "Took": 5400000000000,
					"Notes": "say \"crisp\""}))),
		csvItem(map[string]any{"Task": "Bread", "Count": 1}),
	}
	items := lt.newItems(saved)
	var b bytes.Buffer
	require.NoError(t, lt.WriteCSV(&b, items))
	assert.Equal(t, `$In,$Task,^Done,|Count,#Hours,$Due,$At,$Took,$Notes
,Produce,false,0,0,,,,
Produce,Fruit,false,0,0,,,,
Produce / Fruit,"Apples, red",true,3,1.5,2026-12-09,2026-12-09 14:30,1h30m0s,"say ""crisp"""
,Bread,false,1,0,,,,
`, b.String())

	// it reads back as the same table
	dt := table.New()
	require.NoError(t, dt.ReadCSV(bytes.NewReader(b.Bytes()), tensor.Comma))
	assert.Equal(t, 4, dt.NumRows())
	assert.Equal(t, "Apples, red", dt.Column("Task").String1D(2))
	assert.Equal(t, "Produce / Fruit", dt.Column("In").String1D(2))
	assert.Equal(t, 1.5, dt.Column("Hours").Float1D(2))
	assert.Equal(t, 3, dt.Column("Count").Int1D(2))
}

func TestWriteCSVFlat(t *testing.T) {
	lt := &ListType{Name: "Simple", Fields: []*Field{{Name: "Item"}, {Name: "Done", Type: Check}, {Name: "Item"}}}
	items := lt.newItems([]*Item{csvItem(map[string]any{"Item": "milk"})})
	var b bytes.Buffer
	require.NoError(t, lt.WriteCSV(&b, items))
	// no In column without items in items, and a repeated name is numbered
	assert.Equal(t, "$Item,^Done,$Item 2\nmilk,false,milk\n", b.String())
}

// TestReadCSVRoundTrip tests that a list saved as CSV reads back as the
// same items, of the same type.
func TestReadCSVRoundTrip(t *testing.T) {
	ls := testLists(t, core.NewBody())
	gr := findList(ls, "Groceries")
	lt := ls.TypeOf(gr)
	var b bytes.Buffer
	require.NoError(t, lt.WriteCSV(&b, reflect.ValueOf(ls.values(gr))))
	ls.Current = nil
	rlt, items, isNew, err := ls.ReadCSV(bytes.NewReader(b.Bytes()), tensor.Comma, "Groceries")
	require.NoError(t, err)
	assert.False(t, isNew)
	assert.Same(t, lt, rlt)
	require.NotEmpty(t, items)
	assert.NotEmpty(t, items[0].Items, "the categories")
	var b2 bytes.Buffer
	require.NoError(t, lt.WriteCSV(&b2, lt.newItems(items)))
	assert.Equal(t, b.String(), b2.String())
}

// TestReadCSVNewType tests reading a CSV file of a spreadsheet, whose
// columns are not the fields of a list type, which makes a new type
// with the types of the values of the columns.
func TestReadCSVNewType(t *testing.T) {
	ls := testLists(t, core.NewBody())
	csv := `Name,Count,Price,Due,When,Took,Ok,Notes
pen,3,1.25,2026-12-09,2026-12-09 14:30,1h30m,yes,blue
pad,,2,12/10/2026,,45m,no,
`
	lt, items, isNew, err := ls.ReadCSV(strings.NewReader(csv), tensor.Comma, "Todo")
	require.NoError(t, err)
	assert.True(t, isNew)
	assert.Equal(t, "Todo 2", lt.Name, "a unique type name")
	var types []FieldTypes
	for _, f := range lt.Fields {
		types = append(types, f.Type)
	}
	assert.Equal(t, []FieldTypes{Text, Integer, Number, Date, DateTime, Duration, Check, Text}, types)
	require.Len(t, items, 2)
	var b bytes.Buffer
	require.NoError(t, lt.WriteCSV(&b, lt.newItems(items)))
	assert.Equal(t, `$Name,|Count,#Price,$Due,$When,$Took,^Ok,$Notes
pen,3,1.25,2026-12-09,2026-12-09 14:30,1h30m0s,true,blue
pad,0,2,2026-12-10,,45m0s,false,
`, b.String())
}

// TestReadCSVIn tests that the items that items are in are made if they
// are not in the file before them.
func TestReadCSVIn(t *testing.T) {
	ls := testLists(t, core.NewBody())
	csv := "$In,$Item,^Got\nA / B,x,true\nA,y,false\n,z,false\n"
	lt, items, isNew, err := ls.ReadCSV(strings.NewReader(csv), tensor.Comma, "Test")
	require.NoError(t, err)
	assert.True(t, isNew, "Item and Got are not the fields of a standard type")
	assert.Equal(t, []string{"Item", "Got"}, []string{lt.Fields[0].Name, lt.Fields[1].Name})
	require.Len(t, items, 2)
	a := items[0]
	assert.Equal(t, `"A"`, string(a.Values["Item"]))
	require.Len(t, a.Items, 2)
	assert.Equal(t, `"B"`, string(a.Items[0].Values["Item"]))
	require.Len(t, a.Items[0].Items, 1)
	assert.Equal(t, `"x"`, string(a.Items[0].Items[0].Values["Item"]))
	assert.Equal(t, `true`, string(a.Items[0].Items[0].Values["Got"]))
	assert.Equal(t, `"y"`, string(a.Items[1].Values["Item"]))
	assert.Equal(t, `"z"`, string(items[1].Values["Item"]))
}

// TestImportCSV tests that a CSV file is opened as a new list, named for
// the file, after the current list, with its new type in the library.
func TestImportCSV(t *testing.T) {
	b := core.NewBody()
	ls := testLists(t, b)
	fn := filepath.Join(t.TempDir(), "Supplies.csv")
	require.NoError(t, os.WriteFile(fn, []byte("Thing,Count\npens,3\n"), 0666))
	core.AssertRender(t, b, "import-csv", func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		gr := findList(ls, "Groceries")
		ls.SetCurrent(gr)
		nl, lt, isNew, err := ls.importCSV(fn, gr)
		require.NoError(t, err)
		assert.True(t, isNew)
		assert.Equal(t, "Supplies", nl.Name)
		assert.Equal(t, "Supplies", lt.Name)
		assert.Contains(t, ls.Types, lt)
		assert.Same(t, nl, ls.Current)
		assert.Equal(t, gr.IndexInParent()+1, nl.IndexInParent(), "after the current list")
		require.Len(t, nl.Items, 1)
		assert.Equal(t, `3`, string(nl.Items[0].Values["Count"]))
		ls.Update()
	})
}

// TestListMenu tests the items of the List menu of the toolbar.
func TestListMenu(t *testing.T) {
	b := core.NewBody()
	ls := testLists(t, b)
	tb := core.NewToolbar(b)
	tb.Maker(ls.MakeToolbar)
	ls.SetCurrent(findList(ls, "Groceries"))
	tb.Update()
	var menu *core.Button
	tb.ForWidgetChildren(func(i int, cw core.Widget, cwb *core.WidgetBase) bool {
		if bt, ok := cw.(*core.Button); ok && bt.Text == "List" {
			menu = bt
		}
		return true
	})
	require.NotNil(t, menu)
	require.NotNil(t, menu.Menu)
	m := core.NewScene()
	menu.Menu(m, image.Point{})
	var items []string
	m.ForWidgetChildren(func(i int, cw core.Widget, cwb *core.WidgetBase) bool {
		switch w := cw.(type) {
		case *core.Button:
			items = append(items, w.Text)
		case *core.Separator:
			items = append(items, "-")
		}
		return true
	})
	assert.Equal(t, []string{"Settings", "Edit type", "List types", "-", "Save as CSV", "Open CSV"}, items)
}
