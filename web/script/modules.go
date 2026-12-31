// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
)

// The modules of a page are each transformed by esbuild into a function
// in the CommonJS format (which goja runs), and defined once in the
// registry of the prelude (__defineModule) by URL, with the URLs of the
// modules that it imports. A module is evaluated when it is first
// imported (required), so that the modules that the module scripts of a
// page share are evaluated once, as in browsers (bundling each script on
// its own would evaluate them for each, defining custom elements again).

// moduleDef is the definition of a module: its URL and the script that
// defines it in the registry.
type moduleDef struct {
	url, script string
}

// importsSpec returns whether the given source of a module imports the
// given specifier (with import or export from), as its require calls
// after it is transformed by esbuild are then imports.
func importsSpec(src, spec string) bool {
	for _, q := range []string{`"`, `'`} {
		lit := q + spec + q
		for i := strings.Index(src, lit); i >= 0; {
			before := strings.TrimRight(src[:i], " \t\n(")
			if strings.HasSuffix(before, "from") || strings.HasSuffix(before, "import") {
				return true
			}
			j := strings.Index(src[i+len(lit):], lit)
			if j < 0 {
				break
			}
			i += len(lit) + j
		}
	}
	return false
}

// requireCalls returns the imports of a module transformed by esbuild, in
// order: the arguments of the calls of require, not of methods named require
// (as a.require("util") of lodash in a chunk of GitHub, which was fetched as
// a module).
func requireCalls(src string) (specs []string) {
	for _, c := range findCalls(src, "require") {
		m := requireArg.FindStringSubmatch(src[c[1]:])
		var spec string
		if m != nil && json.Unmarshal([]byte(m[1]), &spec) == nil {
			specs = append(specs, spec)
		}
	}
	return specs
}

// requireArg matches the argument of a call of require.
var requireArg = regexp.MustCompile(`^("(?:[^"\\]|\\.)*")\)`)

// moduleGraph returns the definitions of the module at the given URL
// (with the given code, if not nil, as for a module script in the page,
// and the given import.meta.url, if not "") and of the modules that it
// imports, directly or not, that are not defined in the registry yet.
// The modules are gotten in parallel.
func (e *Engine) moduleGraph(entry string, code *string, metaURL string) ([]moduleDef, error) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	var defs []moduleDef
	var firstErr error
	seen := map[string]bool{}
	var load func(u string, code *string, meta string)
	load = func(u string, code *string, meta string) {
		defer wg.Done()
		var src string
		if code != nil {
			src = *code
		} else {
			var err error
			if src, err = e.getScript(u); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
				return
			}
		}
		script, deps, err := e.transformModule(src, u, meta)
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			return
		}
		defs = append(defs, moduleDef{url: u, script: script})
		for _, d := range deps {
			if !seen[d] && !e.moduleDefined(d) {
				seen[d] = true
				wg.Add(1)
				go load(d, nil, "")
			}
		}
	}
	seen[entry] = true
	wg.Add(1)
	go load(entry, code, metaURL)
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	// a stable order, for tests (they are evaluated when required)
	sort.Slice(defs, func(i, j int) bool { return defs[i].url < defs[j].url })
	return defs, nil
}

// moduleDefined returns whether the module at the given URL has been
// defined in the registry.
func (e *Engine) moduleDefined(u string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.modules[u]
}

// defineModules runs the given definitions of modules (in a task).
func (e *Engine) defineModules(defs []moduleDef) {
	for _, d := range defs {
		if e.moduleDefined(d.url) {
			continue // by another script meanwhile
		}
		e.run(d.url, d.script)
		e.mu.Lock()
		if e.modules == nil {
			e.modules = map[string]bool{}
		}
		e.modules[d.url] = true
		e.mu.Unlock()
	}
}

// transformModule returns the given module source (of the given URL) as
// a script that defines it in the registry, and the URLs of the modules
// that it imports. Its import.meta.url is the given one, if not "", or
// its URL.
func (e *Engine) transformModule(src, u, metaURL string) (string, []string, error) {
	if metaURL == "" {
		metaURL = u
	}
	path := strings.ToLower(strings.Split(strings.Split(u, "#")[0], "?")[0])
	loader := api.LoaderJS
	switch {
	case strings.HasSuffix(path, ".css"):
		src, loader = "", api.LoaderJS // style sheets are not applied
	case strings.HasSuffix(path, ".json"):
		loader = api.LoaderJSON
	default:
		src = rewriteImports(src, u)
		src = setImportMetaURL(src, metaURL)
	}
	opts := api.TransformOptions{
		Loader:     loader,
		Format:     api.FormatCommonJS,
		Target:     api.ESNext,
		Supported:  unsupported,
		Sourcefile: u,
		LogLevel:   api.LogLevelSilent,
	}
	res := api.Transform(src, opts)
	isAsync := false
	names := "" // code for the names of the exports of one with a top-level await
	if len(res.Errors) > 0 && strings.Contains(res.Errors[0].Text, "Top-level await") {
		if async, exports, err := asyncModule(src, u); err == nil {
			res = api.Transform(async, opts)
			isAsync = true
			// (before its imports, which copy the names of what they get:
			// it can import itself, as the main script of MDN, which got
			// no exports, so that its menus and its search did not open)
			nj, _ := json.Marshal(exports)
			names = "__async.names(" + string(nj) + "); "
		}
	}
	if len(res.Errors) > 0 {
		return "", nil, buildError(res.Errors)
	}
	out := string(res.Code)
	// the calls of require in the module itself are not imports (as the
	// optional dependency of framer-motion in a chunk of GitHub,
	// require("@emotion/is-prop-valid") in a try, which failed the module
	// as it was not found): they throw when they run, as in browsers
	own := map[string]bool{}
	for _, spec := range requireCalls(src) {
		if !importsSpec(src, spec) {
			own[spec] = true
		}
	}
	deps := map[string]string{}
	var pairs, urls []string // (the pairs in the order of the imports)
	for _, spec := range requireCalls(out) {
		if own[spec] {
			continue
		}
		if _, ok := deps[spec]; ok {
			continue
		}
		r, err := e.resolveModule(spec, u)
		if err != nil {
			continue // the error is thrown when it is required
		}
		deps[spec] = r
		urls = append(urls, r)
		sj, _ := json.Marshal(spec)
		rj, _ := json.Marshal(r)
		pairs = append(pairs, string(sj)+": "+string(rj))
	}
	// on one line before the code, so that its lines are those of errors
	script := "__defineModule(" + quoteJS(u) + ", {" + strings.Join(pairs, ", ") + "}, function (exports, require, module, __async) { \"use strict\"; " + names + out + "\n}, " + strconv.FormatBool(isAsync) + ");"
	return script, urls, nil
}

// exportList matches the export statement at the end of a module that is
// bundled by esbuild, the only one of its own names.
var exportList = regexp.MustCompile(`(?:^|\n)export \{([^{}]*)\};\s*$`)

// asyncModule returns the given module source (of the given URL), which
// has a top-level await, with its code in an async function, which the
// registry calls (__async) and waits for, as esbuild does not support a
// top-level await in the CommonJS format. The function is given one that
// sets the exports, as functions that return their current values. It also
// returns the names of the exports.
func asyncModule(src, u string) (string, []string, error) {
	// esbuild first bundles the module on its own, for its exports to be
	// in one statement. The specifiers of its imports are marked, to find
	// their statements, as a string can have the text of one.
	const mark = "cogent-import:"
	res := api.Build(api.BuildOptions{
		Stdin:         &api.StdinOptions{Contents: src, Sourcefile: u, Loader: api.LoaderJS},
		Bundle:        true,
		Format:        api.FormatESModule,
		Target:        api.ESNext,
		TreeShaking:   api.TreeShakingFalse,
		LegalComments: api.LegalCommentsNone,
		LogLevel:      api.LogLevelSilent,
		Plugins: []api.Plugin{{Name: "external", Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: ".*"}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				path := args.Path
				if args.Kind == api.ResolveJSImportStatement {
					path = mark + path
				}
				return api.OnResolveResult{Path: path, External: true}, nil
			})
		}}},
	})
	if len(res.Errors) > 0 {
		return "", nil, buildError(res.Errors)
	}
	if len(res.OutputFiles) == 0 {
		return "", nil, errors.New("no output")
	}
	code := string(res.OutputFiles[0].Contents)

	// the exports
	names := []string{}
	var getters []string
	if m := exportList.FindStringSubmatchIndex(code); m != nil {
		for _, ex := range strings.Split(code[m[2]:m[3]], ",") {
			name, as, ok := strings.Cut(strings.TrimSpace(ex), " as ")
			if name == "" {
				continue
			}
			if !ok {
				as = name
			}
			names = append(names, strings.Trim(as, `"`))
			getters = append(getters, as+": () => "+name)
		}
		code = code[:m[0]]
	}

	// the imports, which are moved out of the function
	var imports, body strings.Builder
	for {
		i := strings.Index(code, `"`+mark)
		if i < 0 {
			break
		}
		start := max(strings.LastIndex(code[:i], "\nimport "), strings.LastIndex(code[:i], "\nexport ")) + 1
		end := strings.Index(code[i:], ";\n")
		if end < 0 {
			return "", nil, errors.New("import statement not found")
		}
		end += i + 2
		body.WriteString(code[:start])
		imports.WriteString(code[start:i] + `"` + code[i+1+len(mark):end])
		code = code[end:]
	}
	body.WriteString(code)
	return imports.String() + "__async(async (__exports) => { __exports({" + strings.Join(getters, ", ") + "});\n" + body.String() + "\n});\n", names, nil
}
