// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package lists

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"cogentcore.org/core/base/errors"
	"cogentcore.org/core/base/translate"
	"cogentcore.org/core/core"
	"cogentcore.org/core/tree"
	"cogentcore.org/lab/table"
	"cogentcore.org/lab/tensor"
	"github.com/mitchellh/go-homedir"
)

// inColumn is the name of the column of the table of a list with the items
// that each item is in, as categories, if any item has items in it
// (see [ListType.Table]).
const inColumn = "In"

// Table returns a table of the given items, from [ListType.newItems], with
// a column for each field, of the type of its values, and a row for each
// item, in the order of the list, with the items in each item after it.
// If any item has items in it, as categories, the first column is In, with
// the path of the items that each item is in, as "Produce / Fruit", so that
// the rows can be sorted and filtered, as in a spreadsheet. Check fields
// are bools, integers ints, and numbers float64s; the other fields are
// strings: dates as 2006-01-02 (and 15:04 for a date and time), durations
// as 1h30m, and empty dates and durations as empty strings. The columns
// are named for the fields, with a number after a name that is repeated.
func (lt *ListType) Table(items reflect.Value) *table.Table {
	nested := false
	lt.walkItems(items, func(item reflect.Value) {
		if item.Elem().Field(len(lt.Fields)+1).Len() > 0 {
			nested = true
		}
	})
	dt := table.New()
	used := map[string]bool{}
	addColumn := func(name string, kind reflect.Kind) {
		key := name
		for i := 2; used[key]; i++ {
			key = fmt.Sprintf("%s %d", name, i)
		}
		used[key] = true
		dt.AddColumnOfType(key, kind)
	}
	if nested {
		addColumn(inColumn, reflect.String)
	}
	for _, f := range lt.Fields {
		addColumn(f.Name, f.Type.tableKind())
	}
	var add func(sl reflect.Value, path []string)
	add = func(sl reflect.Value, path []string) {
		for i := range sl.Len() {
			item := sl.Index(i)
			if item.Kind() == reflect.Interface {
				item = item.Elem()
			}
			v := item.Elem()
			row := dt.NumRows()
			dt.AddRows(1)
			col := 0
			if nested {
				dt.ColumnByIndex(col).SetString1D(strings.Join(path, " / "), row)
				col++
			}
			for fi, f := range lt.Fields {
				tsr := dt.ColumnByIndex(col + fi)
				switch x := v.Field(fi).Interface().(type) {
				case int:
					tsr.SetInt1D(x, row)
				case float64:
					tsr.SetFloat1D(x, row)
				default:
					tsr.SetString1D(f.Type.text(x), row)
				}
			}
			add(v.Field(len(lt.Fields)+1), append(slices.Clip(path), lt.Fields[0].Type.text(v.Field(0).Interface())))
		}
	}
	add(items.Elem(), nil)
	return dt
}

// tableKind returns the kind of the values of a column of this type of
// field in a table of a list (see [ListType.Table]).
func (ft FieldTypes) tableKind() reflect.Kind {
	switch ft {
	case Check:
		return reflect.Bool
	case Integer:
		return reflect.Int
	case Number:
		return reflect.Float64
	}
	return reflect.String
}

// text returns the text of the given value of a field of this type,
// as in a table of a list (see [ListType.Table]).
func (ft FieldTypes) text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case time.Time:
		if x.IsZero() {
			return ""
		}
		if ft == Date {
			return x.Format(time.DateOnly)
		}
		return x.Format("2006-01-02 15:04")
	case time.Duration:
		if x == 0 {
			return ""
		}
		return x.String()
	}
	return ""
}

// WriteCSV writes the given items, from [ListType.newItems], to the given
// writer as CSV, from their [ListType.Table], with its headers, which have
// the types of the columns ($Task for text, ^Done for a check, |Priority for
// an integer, and #Hours for a number), so that it reads back as the same
// table (as with [table.Table.OpenCSV]).
func (lt *ListType) WriteCSV(w io.Writer, items reflect.Value) error {
	return lt.Table(items).WriteCSV(w, tensor.Comma, table.Headers)
}

// exportCSV saves the items of the given list to the given CSV file.
func (ls *Lists) exportCSV(l *List, filename string) error {
	lt := ls.TypeOf(l)
	f, err := os.Create(filename)
	if err != nil {
		return err
	}
	err = lt.WriteCSV(f, reflect.ValueOf(ls.values(l)))
	return errors.Join(err, f.Close())
}

// promptExportCSV prompts for the CSV file to save the items of the given
// list to, starting as the name of the list in Downloads.
func (ls *Lists) promptExportCSV(ctx core.Widget, l *List) {
	fb := core.NewSoloFuncButton(ctx).SetFunc(func(filename core.Filename) error {
		if err := ls.exportCSV(l, string(filename)); err != nil {
			return err
		}
		core.SetWorkingDir(string(filename))
		core.MessageSnackbar(ctx, translate.Sprintf("Exported %s to %s", l.Name, string(filename)))
		return nil
	})
	fb.SetText(translate.Sprintf("Export %s as CSV", l.Name))
	fb.Args[0].Value = core.Filename(filepath.Join(errors.Log1(homedir.Dir()), "Downloads", l.Name+".csv"))
	fb.CallFunc()
}

// csvTimeLayouts are the layouts of the dates and times of CSV files that
// are imported (see [parseCSVTime]), with those that have a time of day
// after those that do not.
var csvTimeLayouts = []string{
	time.DateOnly, "1/2/2006", "01/02/2006", "Jan 2, 2006", "2 Jan 2006",
	"2006-01-02 15:04", time.DateTime, time.RFC3339, "2006-01-02T15:04", "1/2/2006 15:04", "1/2/2006 3:04 PM",
}

// csvDateLayouts is the number of [csvTimeLayouts] without a time of day.
const csvDateLayouts = 5

// parseCSVTime parses a date or a date and time in a CSV file, in the
// local time zone, returning whether it has a time of day.
func parseCSVTime(s string) (t time.Time, hasTime bool, err error) {
	for i, layout := range csvTimeLayouts {
		if t, err = time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, i >= csvDateLayouts, nil
		}
	}
	return time.Time{}, false, fmt.Errorf("%q is not a date", s)
}

// csvValue returns the value of a field of the given type from the given
// row of the given column of a table read from a CSV file, and whether it
// has one (an empty cell or a value that is not of the type has none, so
// that the field has its default value).
func (ft FieldTypes) csvValue(col tensor.Tensor, row int) (any, bool) {
	if !col.IsString() {
		// an empty cell is read as NaN, which is MinInt64 in an int column
		// on amd64 (and 0 on arm64)
		if f := col.Float1D(row); math.IsNaN(f) || (col.DataType() == reflect.Int && col.Int1D(row) == math.MinInt64) {
			return nil, false
		}
	}
	s := strings.TrimSpace(col.String1D(row))
	if s == "" {
		return nil, false
	}
	switch ft {
	case Text:
		return s, true
	case Check:
		b, err := strconv.ParseBool(strings.ToLower(s))
		if err != nil {
			switch strings.ToLower(s) {
			case "yes", "y", "x", "✓":
				return true, true
			case "no", "n":
				return false, true
			}
			return nil, false
		}
		return b, true
	case Integer, Number:
		f, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
		if err != nil {
			return nil, false
		}
		if ft == Integer {
			return int(math.Round(f)), true
		}
		return f, true
	case Date, DateTime:
		t, _, err := parseCSVTime(s)
		if err != nil {
			return nil, false
		}
		return t, true
	case Duration:
		d, err := time.ParseDuration(s)
		if err != nil {
			return nil, false
		}
		return d, true
	}
	return nil, false
}

// csvFieldType returns the type of a field for the given column of a table
// read from a CSV file, for a new list type (see [Lists.ReadCSV]): Check
// for bools, Integer for ints, Number for floats, and for text, Check,
// Date, DateTime, or Duration if all of its values are true or false (or
// yes or no), dates (without or with times), or durations, and Text
// otherwise.
func csvFieldType(col tensor.Tensor) FieldTypes {
	switch {
	case col.DataType() == reflect.Bool:
		return Check
	case col.DataType() >= reflect.Int && col.DataType() <= reflect.Uintptr:
		return Integer
	case !col.IsString():
		return Number
	}
	bools, dates, times, durations, n := 0, 0, 0, 0, 0
	for row := range col.Len() {
		s := strings.TrimSpace(col.String1D(row))
		if s == "" {
			continue
		}
		n++
		switch strings.ToLower(s) {
		case "true", "false", "yes", "no":
			bools++
			continue
		}
		if _, hasTime, err := parseCSVTime(s); err == nil {
			if hasTime {
				times++
			} else {
				dates++
			}
		} else if _, err := time.ParseDuration(s); err == nil {
			durations++
		}
	}
	switch {
	case n == 0:
		return Text
	case bools == n:
		return Check
	case dates == n:
		return Date
	case dates+times == n:
		return DateTime
	case durations == n:
		return Duration
	}
	return Text
}

// typeForColumns returns the list type whose fields have the given names,
// in any order, preferring that of the current list, or nil if none do.
func (ls *Lists) typeForColumns(names []string) *ListType {
	match := func(lt *ListType) bool {
		if lt == nil || len(lt.Fields) != len(names) {
			return false
		}
		for _, f := range lt.Fields {
			if !slices.Contains(names, f.Name) {
				return false
			}
		}
		return true
	}
	if cur := ls.Current; cur != nil && !cur.IsGroup() && match(ls.TypeOf(cur)) {
		return ls.TypeOf(cur)
	}
	for _, lt := range ls.Types {
		if match(lt) {
			return lt
		}
	}
	return nil
}

// ReadCSV reads the items of a list from a CSV file (as written by
// [ListType.WriteCSV], or by a spreadsheet), returning their list type and
// whether it is a new type, which is not yet in [Lists.Types]. Its columns
// are the fields of the items, after an In column with the items that each
// item is in, as "Produce / Fruit", if any (which are made if they are not
// in the file before the item). If they are the fields of a list type (as
// in a file exported from a list of the type), it is the type, preferring
// that of the current list; otherwise, the new type has a field for each
// column (see [csvFieldType]), and the given name, made unique.
func (ls *Lists) ReadCSV(r io.Reader, delim tensor.Delims, name string) (*ListType, []*Item, bool, error) {
	dt := table.New()
	if err := dt.ReadCSV(r, delim); err != nil {
		return nil, nil, false, err
	}
	if dt.NumColumns() == 0 {
		return nil, nil, false, errors.New("the file has no columns")
	}
	names := slices.Clone(dt.Columns.Keys)
	cols := slices.Clone(dt.Columns.Values)
	lt := ls.typeForColumns(names)
	in := -1
	if lt == nil && names[0] == inColumn && cols[0].IsString() && len(names) > 1 {
		in = 0
		lt = ls.typeForColumns(names[1:])
	}
	fnames, fcols := names[in+1:], cols[in+1:]
	isNew := lt == nil
	if isNew {
		lt = &ListType{Name: ls.uniqueTypeName(name)}
		for i, nm := range fnames {
			lt.Fields = append(lt.Fields, &Field{Name: nm, Type: csvFieldType(fcols[i])})
		}
	}
	colOf := make([]tensor.Tensor, len(lt.Fields)) // the column of each field
	for fi, f := range lt.Fields {
		colOf[fi] = fcols[slices.Index(fnames, f.Name)]
	}
	var items []*Item
	byPath := map[string]*Item{} // the items by their paths, for In
	var itemAt func(path string) *Item
	itemAt = func(path string) *Item { // the item at the path, made if needed
		if path == "" {
			return nil
		}
		if it := byPath[path]; it != nil {
			return it
		}
		parent, first := "", path
		if i := strings.LastIndex(path, " / "); i >= 0 {
			parent, first = path[:i], path[i+3:]
		}
		it := &Item{Values: map[string]json.RawMessage{lt.Fields[0].Name: valueJSON(first)}}
		if p := itemAt(parent); p != nil {
			p.Items = append(p.Items, it)
		} else {
			items = append(items, it)
		}
		byPath[path] = it
		return it
	}
	for row := range dt.NumRows() {
		it := &Item{Values: map[string]json.RawMessage{}}
		for fi, f := range lt.Fields {
			if v, ok := f.Type.csvValue(colOf[fi], row); ok {
				it.Values[f.Name] = valueJSON(v)
			}
		}
		path := ""
		if in >= 0 {
			path = strings.TrimSpace(cols[in].String1D(row))
		}
		if p := itemAt(path); p != nil {
			p.Items = append(p.Items, it)
		} else {
			items = append(items, it)
		}
		key := strings.TrimSpace(colOf[0].String1D(row))
		if path != "" {
			key = path + " / " + key
		}
		if byPath[key] == nil {
			byPath[key] = it
		}
	}
	return lt, items, isNew, nil
}

// valueJSON returns the JSON of a value of a field of an item, as in
// [ListType.savedItems].
func valueJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	errors.Log(err)
	return b
}

// uniqueTypeName returns the given name for a new list type, with a number
// added if a list type has it.
func (ls *Lists) uniqueTypeName(name string) string {
	taken := func(nm string) bool {
		return slices.ContainsFunc(ls.Types, func(lt *ListType) bool { return lt.Name == nm })
	}
	nm := name
	for i := 2; taken(nm); i++ {
		nm = fmt.Sprintf("%s %d", name, i)
	}
	return nm
}

// importCSV makes a new list of the items in the given CSV file (see
// [Lists.ReadCSV]), named for the file, at the end of the given group, or
// after the given list, with a new list type if needed, which it returns
// with the list. Files ending in .tsv or .tab are tab separated.
func (ls *Lists) importCSV(filename string, at *List) (*List, *ListType, bool, error) {
	f, err := os.Open(filename)
	if err != nil {
		return nil, nil, false, err
	}
	defer f.Close()
	delim := tensor.Comma
	if ext := strings.ToLower(filepath.Ext(filename)); ext == ".tsv" || ext == ".tab" {
		delim = tensor.Tab
	}
	name := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	lt, items, isNew, err := ls.ReadCSV(f, delim, name)
	if err != nil {
		return nil, nil, false, err
	}
	if isNew {
		ls.Types = append(ls.Types, lt)
	}
	nl := tree.New[List]()
	nl.TypeName = lt.Name
	nl.Items = items
	ls.addList(nl, at, name)
	return nl, lt, isNew, nil
}

// promptImportCSV prompts for a CSV file to import as a new list (see
// [Lists.importCSV]), starting in Downloads.
func (ls *Lists) promptImportCSV(ctx core.Widget, at *List) {
	fb := core.NewSoloFuncButton(ctx).SetFunc(func(filename core.Filename) error {
		nl, lt, isNew, err := ls.importCSV(string(filename), at)
		if err != nil {
			return err
		}
		core.SetWorkingDir(string(filename))
		msg := "Imported " + nl.Name + ", a list of type " + lt.Name
		if isNew {
			msg += ", a new type made from its columns"
		}
		core.MessageSnackbar(ls, msg)
		return nil
	})
	fb.SetText("Import CSV as a new list")
	fb.Args[0].Value = core.Filename(filepath.Join(errors.Log1(homedir.Dir()), "Downloads") + string(filepath.Separator))
	fb.CallFunc()
}
