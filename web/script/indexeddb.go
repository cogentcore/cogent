// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	_ "embed"
	"maps"
	"slices"

	"github.com/dop251/goja"
)

// indexeddbSource has the classes of IndexedDB, as a function of __dom.
//
//go:embed indexeddb.js
var indexeddbSource string

// idbDatabase is a database of IndexedDB of an origin, in a [Storage].
type idbDatabase struct {
	// rev is the number of the last change, by which the pages know that
	// their copy is old.
	rev int

	// schema is the version, stores and indexes, as JSON, "" if there is
	// no database (as when it was deleted).
	schema string

	// stores has the records of each object store: the values by the
	// keys, both as indexeddb.js encodes them.
	stores map[string]map[string]string
}

// database returns the database of the given origin and name, making an
// empty one if needed. The mutex must be locked.
func (s *Storage) database(origin, name string) *idbDatabase {
	a := s.dbs[origin]
	if a == nil {
		a = map[string]*idbDatabase{}
		if s.dbs == nil {
			s.dbs = map[string]map[string]*idbDatabase{}
		}
		s.dbs[origin] = a
	}
	db := a[name]
	if db == nil {
		db = &idbDatabase{stores: map[string]map[string]string{}}
		a[name] = db
	}
	return db
}

// change makes the given changes, each of an op (put, delete, or drop, of a
// store) with its store, key and value, and the schema.
func (db *idbDatabase) change(schema string, ops, stores, keys, values []string) {
	db.schema = schema
	db.rev++
	for i, op := range ops {
		st := db.stores[stores[i]]
		switch op {
		case "put":
			if st == nil {
				st = map[string]string{}
				db.stores[stores[i]] = st
			}
			st[keys[i]] = values[i]
		case "delete":
			delete(st, keys[i])
		case "drop":
			delete(db.stores, stores[i])
		}
	}
}

// defineIndexedDB defines the functions of IndexedDB for indexeddb.js.
func (e *Engine) defineIndexedDB(set func(name string, f func(call goja.FunctionCall) goja.Value)) {
	vm, s := e.vm, e.opts.Storage
	if s == nil {
		s = NewStorage() // (only for this page)
	}
	site := origin(e.opts.PageURL)
	set("idbSource", func(call goja.FunctionCall) goja.Value {
		prog, err := goja.Compile("indexeddb.js", indexeddbSource, false)
		if err == nil {
			var v goja.Value
			if v, err = vm.RunProgram(prog); err == nil {
				return v
			}
		}
		panic(vm.NewGoError(err))
	})
	// idbPost(f) calls the function in another task.
	set("idbPost", func(call goja.FunctionCall) goja.Value {
		f, ok := goja.AssertFunction(call.Argument(0))
		if !ok {
			return nil
		}
		e.Post(func() {
			if _, err := f(goja.Undefined()); err != nil {
				e.reportError(err)
			}
		})
		return nil
	})
	// idbLoad(name, rev) returns the rev, schema, and records (as the arrays
	// of their stores, keys and values) of a database, or null if it has
	// not changed since the given rev.
	set("idbLoad", func(call goja.FunctionCall) goja.Value {
		s.mu.Lock()
		defer s.mu.Unlock()
		db := s.database(site, call.Argument(0).String())
		if int(call.Argument(1).ToInteger()) == db.rev {
			return goja.Null()
		}
		var stores, keys, values []any
		for name, st := range db.stores {
			for k, v := range st {
				stores, keys, values = append(stores, name), append(keys, k), append(values, v)
			}
		}
		return vm.NewArray(db.rev, db.schema, vm.NewArray(stores...), vm.NewArray(keys...), vm.NewArray(values...))
	})
	// idbCommit(name, rev, schema, ops, stores, keys, values) makes the
	// changes of a transaction, returning the new rev, or -1 if the database
	// was changed since the given one, for which it is to be gotten again.
	set("idbCommit", func(call goja.FunctionCall) goja.Value {
		var lists [4][]string
		for i := range lists {
			if err := vm.ExportTo(call.Argument(3+i), &lists[i]); err != nil {
				panic(vm.NewGoError(err))
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		db := s.database(site, call.Argument(0).String())
		same := int(call.Argument(1).ToInteger()) == db.rev
		db.change(call.Argument(2).String(), lists[0], lists[1], lists[2], lists[3])
		if !same {
			return vm.ToValue(-1)
		}
		return vm.ToValue(db.rev)
	})
	// idbDelete(name) deletes a database, which others then have as empty.
	set("idbDelete", func(call goja.FunctionCall) goja.Value {
		s.mu.Lock()
		defer s.mu.Unlock()
		db := s.database(site, call.Argument(0).String())
		db.schema, db.stores = "", map[string]map[string]string{}
		db.rev++
		return nil
	})
	// idbList() returns the names of the databases.
	set("idbList", func(call goja.FunctionCall) goja.Value {
		s.mu.Lock()
		defer s.mu.Unlock()
		var names []any
		for _, name := range slices.Sorted(maps.Keys(s.dbs[site])) {
			if s.dbs[site][name].schema != "" {
				names = append(names, name)
			}
		}
		return vm.NewArray(names...)
	})
}
