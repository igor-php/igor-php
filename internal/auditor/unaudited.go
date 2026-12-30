package auditor

import (
	"maps"
	"sort"

	"github.com/igor-php/igor-php/internal/analyzer"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// maxUnauditedClasses bounds the classes read to follow the calls into code the audit leaves out.
const maxUnauditedClasses = 500

// unauditedReader knows, on top of the audited classes, those the container injects and the audit
// leaves out (ignore_vendors, a single file), with their parents and traits. Nothing it reads is
// reported: it can only clear a call, never turn it into an error.
type unauditedReader struct {
	known *Auditor
	// scan audits the missing files apart: they must neither count as audited nor feed the
	// reachability walk.
	scan    *Auditor
	sources map[string]analyzer.SourceMarks
}

// readUnaudited reads the classes missing to follow the calls on the bound classes. Only a class
// the container names is worth it: another one may be a subclass igor knows nothing of. It
// returns nil when no class is missing.
func (a *Auditor) readUnaudited(bound map[dependencyBinding]boundClass) *unauditedReader {
	a.mu.Lock()
	known := &Auditor{
		Config:           a.Config,
		classShapes:      maps.Clone(a.classShapes),
		methodStates:     maps.Clone(a.methodStates),
		classParents:     maps.Clone(a.classParents),
		interfaceParents: maps.Clone(a.interfaceParents),
	}
	scan := NewAuditor(a.Config)
	scan.Bridge = a.Bridge
	scan.NonSharedServices = a.NonSharedServices
	scan.InterfaceAliases = a.InterfaceAliases
	scan.FileContentOverrides = a.FileContentOverrides
	scan.composer = a.composer
	// The declarations the audit parsed serve again: a type lookup may go through every service
	scan.classDecls = maps.Clone(a.classDecls)
	scan.sharedTypes = maps.Clone(a.sharedTypes)
	maps.Copy(scan.methodSignatureCache, a.methodSignatureCache)
	maps.Copy(scan.parentClassCache, a.parentClassCache)
	a.mu.Unlock()
	if known.classShapes == nil {
		known.classShapes = map[string]analyzer.ClassShape{}
	}
	if known.methodStates == nil {
		known.methodStates = map[string]map[string]analyzer.MethodState{}
	}

	reader := &unauditedReader{known: known, scan: scan, sources: map[string]analyzer.SourceMarks{}}
	var queue []string
	for _, b := range bound {
		if b.exact {
			queue = append(queue, b.class)
		}
	}
	sort.Strings(queue)
	seen := map[string]bool{}
	for read := 0; len(queue) > 0 && read < maxUnauditedClasses; {
		class := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if class == "" || seen[class] || a.IsSafeNamespace(class) {
			continue
		}
		seen[class] = true
		if _, audited := known.classShapes[class]; !audited {
			read++
			if !reader.read(a, class) {
				continue
			}
		}
		queue = append(queue, known.classParents[class])
		queue = append(queue, known.classShapes[class].Traits...)
	}
	if len(reader.sources) == 0 {
		return nil
	}
	return reader
}

// read adds a class to those the reader knows. It reports whether its file declares it.
func (r *unauditedReader) read(a *Auditor, class string) bool {
	path := a.classFile(class)
	if path == "" {
		return false
	}
	scan := r.scan
	if _, err := scan.Audit(path, nil); err != nil {
		return false
	}
	shape, declared := scan.classShapes[class]
	if !declared {
		return false
	}
	r.known.classShapes[class] = shape
	r.known.methodStates[class] = scan.methodStates[class]
	if parent := scan.classParents[class]; parent != "" {
		r.known.classParents[class] = parent
	}
	r.sources[class] = unreported(scan.sourceMarks[class])
	return true
}

// unreported leaves out the marks of the findings: those of a class the audit leaves out are not
// in the report, so they answer for nothing.
func unreported(marks analyzer.SourceMarks) analyzer.SourceMarks {
	kept := analyzer.SourceMarks{Pass: marks.Pass, Writes: maps.Clone(marks.Writes), Calls: maps.Clone(marks.Calls)}
	maps.DeleteFunc(kept.Writes, func(_ int, mark analyzer.SourceMark) bool { return mark == analyzer.SourceReported })
	maps.DeleteFunc(kept.Calls, func(_ analyzer.SourceCall, mark analyzer.SourceMark) bool { return mark == analyzer.SourceReported })
	return kept
}

// mergeSources adds the marks of the classes read apart to those of the audited classes, once for
// the whole pass.
func (r *unauditedReader) mergeSources(audited map[string]analyzer.SourceMarks) map[string]analyzer.SourceMarks {
	if r == nil {
		return nil
	}
	sources := make(map[string]analyzer.SourceMarks, len(audited)+len(r.sources))
	maps.Copy(sources, audited)
	maps.Copy(sources, r.sources)
	return sources
}

// settles reports whether the call changes nothing, or nothing its class does not deal with, once
// the classes the audit leaves out are read too.
func (r *unauditedReader) settles(callee *symbol.CallRef, bound boundClass, sources map[string]analyzer.SourceMarks) bool {
	return r != nil && bound.exact && r.known.readCall(callee, bound, sources) == callSettled
}
