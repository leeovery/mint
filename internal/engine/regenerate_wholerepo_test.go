package engine_test

import (
	"mint/internal/engine"
	"mint/internal/gitrepo"
)

// A regenerate runs on the part its request names. These put a request on the repo at
// root, released whole.

func runAt(root string, req engine.RegenerateRunRequest) engine.RegenerateRunRequest {
	req.Part = gitrepo.Part{Root: root}
	return req
}

func writeAt(root string, req engine.RegenerateWriteRequest) engine.RegenerateWriteRequest {
	req.Part = gitrepo.Part{Root: root}
	return req
}

func batchAt(root string, req engine.BatchRegenerateRequest) engine.BatchRegenerateRequest {
	req.Part = gitrepo.Part{Root: root}
	return req
}

func allRunAt(root string, req engine.RegenerateAllRunRequest) engine.RegenerateAllRunRequest {
	req.Part = gitrepo.Part{Root: root}
	return req
}
