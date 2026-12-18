package auditor

import (
	"slices"
	"sync"
)

// indexWorkers is how many files IndexClassFiles reads at once.
const indexWorkers = 16

// IndexClassFiles records the file declaring each class and trait of paths, before any of them is
// audited. The files of an audit are audited in parallel: without it, the type lookups of a file
// would only see the classes of the files audited before it. A class declared by two files is
// read from the first one in path order.
func (a *Auditor) IndexClassFiles(paths []string) {
	sorted := slices.Sorted(slices.Values(paths))
	declared := make([][]string, len(sorted))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(indexWorkers, len(sorted)) {
		wg.Go(func() {
			for i := range jobs {
				declared[i], _ = a.ExtractFQCNs(sorted[i])
			}
		})
	}
	for i := range sorted {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	for i, classes := range declared {
		for _, class := range classes {
			a.recordClassFile(class, sorted[i])
		}
	}
}
