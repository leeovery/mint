package engine_test

import (
	"mint/internal/engine"
	"mint/internal/gitrepo"
)

// A regenerate runs on the releasable its request names. These put a request on the repo at
// root, released whole.

func runAt(root string, req engine.RegenerateRunRequest) engine.RegenerateRunRequest {
	req.Releasable = gitrepo.Releasable{Root: root}
	return req
}

func writeAt(root string, req engine.RegenerateWriteRequest) engine.RegenerateWriteRequest {
	req.Releasable = gitrepo.Releasable{Root: root}
	return req
}

func batchAt(root string, req engine.BatchRegenerateRequest) engine.BatchRegenerateRequest {
	req.Releasable = gitrepo.Releasable{Root: root}
	return req
}

func allRunAt(root string, req engine.RegenerateAllRunRequest) engine.RegenerateAllRunRequest {
	req.Releasable = gitrepo.Releasable{Root: root}
	return req
}
