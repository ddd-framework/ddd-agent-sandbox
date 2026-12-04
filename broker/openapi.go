package main

// The OpenAPI 3.1 document of the public API (control plane and data plane), served at /openapi.json and
// /swagger.json. Never the runners' internal routes.

func ref(name string) map[string]any {
	return map[string]any{"$ref": "#/components/schemas/" + name}
}

func object(properties map[string]any, required ...string) map[string]any {
	schema := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func typed(kind string, description ...string) map[string]any {
	schema := map[string]any{"type": kind}
	if len(description) > 0 {
		schema["description"] = description[0]
	}
	return schema
}

func jsonBody(schema map[string]any) map[string]any {
	return map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": schema}}}
}

func jsonAnswer(description string, schema map[string]any) map[string]any {
	return map[string]any{"description": description, "content": map[string]any{"application/json": map[string]any{"schema": schema}}}
}

func errorAnswers(statuses ...string) map[string]any {
	answers := map[string]any{}
	for _, status := range statuses {
		answers[status] = map[string]any{"$ref": "#/components/responses/Error"}
	}
	return answers
}

func operation(summary, tag string, security string, answers map[string]any, extra map[string]any) map[string]any {
	op := map[string]any{"summary": summary, "tags": []string{tag}, "responses": answers}
	if security != "" {
		op["security"] = []map[string]any{{security: []string{}}}
	} else {
		op["security"] = []map[string]any{}
	}
	for key, value := range extra {
		op[key] = value
	}
	return op
}

func merge(maps ...map[string]any) map[string]any {
	result := map[string]any{}
	for _, item := range maps {
		for key, value := range item {
			result[key] = value
		}
	}
	return result
}

func pathParameter(name string) map[string]any {
	return map[string]any{"name": name, "in": "path", "required": true, "schema": typed("string")}
}

func queryParameter(name, kind string) map[string]any {
	return map[string]any{"name": name, "in": "query", "required": false, "schema": typed(kind)}
}

func openAPIDocument() map[string]any {
	stringMap := map[string]any{"type": "object", "additionalProperties": typed("string")}
	sandbox := []any{pathParameter("id")}
	execPath := []any{pathParameter("id"), pathParameter("execId")}
	control, data := "apiKey", "sandboxToken"
	paths := map[string]any{
		"/v1/sandboxes": map[string]any{
			"post": operation("Create a sandbox (or return the live one of the workspace key)", "Sandboxes", control,
				merge(map[string]any{"201": jsonAnswer("created", ref("CreateAnswer")), "200": jsonAnswer("a live sandbox of this workspace key (created: false)", ref("CreateAnswer"))},
					errorAnswers("400", "401", "403", "409", "413", "429", "502", "503")),
				map[string]any{"requestBody": jsonBody(ref("CreateRequest"))}),
			"get": operation("List the tenant's live sandboxes", "Sandboxes", control,
				merge(map[string]any{"200": jsonAnswer("list", object(map[string]any{"sandboxes": map[string]any{"type": "array", "items": ref("Sandbox")}, "nextCursor": typed("string")}, "sandboxes"))},
					errorAnswers("400", "401", "403", "429")),
				map[string]any{"parameters": []any{queryParameter("workspaceKey", "string"), queryParameter("limit", "integer"), queryParameter("cursor", "string")}}),
		},
		"/v1/sandboxes/{id}": map[string]any{
			"parameters": sandbox,
			"get":        operation("Read one sandbox", "Sandboxes", control, merge(map[string]any{"200": jsonAnswer("the sandbox", ref("Sandbox"))}, errorAnswers("401", "403", "404", "410", "502", "503")), nil),
			"patch": operation("Change idle timeout, lifetime or metadata", "Sandboxes", control,
				merge(map[string]any{"200": jsonAnswer("the sandbox", ref("Sandbox"))}, errorAnswers("400", "401", "403", "404", "410")),
				map[string]any{"requestBody": jsonBody(object(map[string]any{"idleTimeoutSeconds": typed("integer"), "extendLifetimeSeconds": typed("integer"), "metadata": stringMap}))}),
			"delete": operation("Release the sandbox (kill, wipe)", "Sandboxes", control,
				merge(map[string]any{"200": jsonAnswer("released", object(map[string]any{"released": typed("boolean"), "durationMs": typed("integer")}))}, errorAnswers("401", "403", "404", "410")), nil),
		},
		"/v1/sandboxes/{id}/token": map[string]any{
			"parameters": sandbox,
			"post": operation("Mint a sandbox token", "Sandboxes", control,
				merge(map[string]any{"200": jsonAnswer("token", object(map[string]any{"token": typed("string"), "tokenExpiresAt": typed("string"), "generation": typed("integer")}))}, errorAnswers("400", "401", "403", "404", "410")),
				map[string]any{"requestBody": map[string]any{"required": false, "content": map[string]any{"application/json": map[string]any{"schema": object(map[string]any{
					"ttlSeconds": typed("integer", "60-86400, never past the sandbox's expiry"), "scope": map[string]any{"type": "array", "items": map[string]any{"enum": []string{"exec", "files", "drive", "read"}}},
					"revokeOlder": typed("boolean", "every earlier token of this sandbox stops at once")})}}}}),
		},
		"/v1/pools": map[string]any{"get": operation("Pools the tenant may use", "Service", control,
			merge(map[string]any{"200": jsonAnswer("pools", object(map[string]any{"pools": map[string]any{"type": "array", "items": object(map[string]any{
				"name": typed("string"), "total": typed("integer"), "idle": typed("integer"), "runtimeClass": typed("string"), "runner": ref("RunnerInfo"), "limits": typed("object")})}}))}, errorAnswers("401", "403")), nil)},
		"/v1/me": map[string]any{"get": operation("The calling key: tenant, scopes, quota, usage", "Service", control,
			merge(map[string]any{"200": jsonAnswer("the key", object(map[string]any{"tenant": typed("string"), "keyId": typed("string"),
				"scopes": map[string]any{"type": "array", "items": typed("string")}, "quota": typed("object"), "limits": typed("object"), "usage": typed("object")}))}, errorAnswers("401")), nil)},
		"/healthz": map[string]any{"get": operation("Health", "Service", "", map[string]any{"200": jsonAnswer("ok", typed("object"))}, nil)},
	}
	for _, kind := range []string{"processes", "events", "history", "disk"} {
		paths["/v1/sandboxes/{id}/"+kind] = map[string]any{"parameters": sandbox, "get": operation("Inspect: "+kind+" (env values masked)", "Inspect", control,
			merge(map[string]any{"200": jsonAnswer(kind, typed("object"))}, errorAnswers("401", "403", "404", "410")),
			map[string]any{"parameters": []any{queryParameter("limit", "integer")}})}
	}
	dataPaths := map[string]map[string]any{
		"/restore": {"post": operation("Restore files or the drive block, once, before the first exec", "Data plane", data,
			merge(map[string]any{"200": jsonAnswer("restored", typed("object"))}, errorAnswers("400", "401", "403", "409", "410", "413")),
			map[string]any{"requestBody": jsonBody(object(map[string]any{"files": map[string]any{"type": "array", "items": object(map[string]any{
				"path": typed("string"), "contentBase64": typed("string"), "mode": typed("string"), "mtime": typed("string")}, "path", "contentBase64")},
				"mode": map[string]any{"enum": []string{"files", "drive"}}, "drive": typed("object")}))})},
		"/execs": {
			"post": operation("Start a command", "Data plane", data,
				merge(map[string]any{"201": jsonAnswer("started", ref("Exec"))}, errorAnswers("400", "401", "403", "409", "410", "413", "429")),
				map[string]any{"requestBody": jsonBody(object(map[string]any{"command": typed("string"), "cwd": typed("string"), "shell": typed("string"),
					"timeoutSeconds": typed("integer"), "background": typed("boolean"), "waitSeconds": typed("integer", "0-60")}, "command"))}),
			"get": operation("Last execs (at most 100)", "Data plane", data, merge(map[string]any{"200": jsonAnswer("execs", typed("object"))}, errorAnswers("401", "403", "410")),
				map[string]any{"parameters": []any{queryParameter("limit", "integer")}}),
		},
		"/execs/{execId}": {"get": operation("One exec", "Data plane", data, merge(map[string]any{"200": jsonAnswer("exec", ref("Exec"))}, errorAnswers("401", "403", "404", "410")), nil)},
		"/execs/{execId}/events": {"get": operation("Follow an exec's events (NDJSON, long poll ≤ 60 s)", "Data plane", data,
			merge(map[string]any{"200": map[string]any{"description": "one JSON object per line: stdout, stderr, request, resumed, exit, gap, heartbeat, end",
				"content": map[string]any{"application/x-ndjson": map[string]any{"schema": typed("string")}}}}, errorAnswers("400", "401", "403", "404", "410")),
			map[string]any{"parameters": []any{queryParameter("after", "integer"), queryParameter("waitSeconds", "integer")}})},
		"/execs/{execId}/continue": {"post": operation("Answer the exec's pending drive requests", "Data plane", data,
			merge(map[string]any{"202": jsonAnswer("accepted", typed("object"))}, errorAnswers("400", "401", "403", "404", "410", "413")),
			map[string]any{"requestBody": jsonBody(object(map[string]any{"responses": map[string]any{"type": "array", "items": typed("object")}}, "responses"))})},
		"/execs/{execId}/kill": {"post": operation("Kill the exec", "Data plane", data,
			merge(map[string]any{"200": jsonAnswer("exec", ref("Exec"))}, errorAnswers("401", "403", "404", "410")),
			map[string]any{"requestBody": map[string]any{"required": false, "content": map[string]any{"application/json": map[string]any{"schema": object(map[string]any{"signal": map[string]any{"enum": []string{"TERM", "KILL"}}})}}}})},
		"/files": {"get": operation("List one directory (≤ 2,000 entries)", "Data plane", data,
			merge(map[string]any{"200": jsonAnswer("listing", typed("object"))}, errorAnswers("401", "403", "404", "410")),
			map[string]any{"parameters": []any{queryParameter("path", "string")}})},
		"/files/{path}": {
			"get": operation("Read a file", "Data plane", data, merge(map[string]any{"200": map[string]any{"description": "bytes",
				"content": map[string]any{"application/octet-stream": map[string]any{"schema": map[string]any{"type": "string", "contentMediaType": "application/octet-stream"}}}}},
				errorAnswers("401", "403", "404", "409", "410")), map[string]any{"parameters": []any{pathParameter("path")}}),
			"put": operation("Write a file (Content-Length required, ≤ 1 GiB)", "Data plane", data,
				merge(map[string]any{"200": jsonAnswer("written", object(map[string]any{"path": typed("string"), "size": typed("integer"), "sha256": typed("string")}))},
					errorAnswers("400", "401", "403", "410", "411", "413")),
				map[string]any{"parameters": []any{pathParameter("path"), queryParameter("mode", "string"), queryParameter("mtime", "string")},
					"requestBody": map[string]any{"required": true, "content": map[string]any{"application/octet-stream": map[string]any{"schema": map[string]any{"type": "string", "contentMediaType": "application/octet-stream"}}}}}),
		},
		"/manifest":     {"get": operation("Workspace manifest", "Data plane", data, merge(map[string]any{"200": jsonAnswer("manifest", typed("object"))}, errorAnswers("401", "403", "410")), nil)},
		"/drive/status": {"get": operation("Drive mode status", "Drive", data, merge(map[string]any{"200": jsonAnswer("status", typed("object"))}, errorAnswers("401", "403", "409", "410")), nil)},
		"/drive/blobs/{sha256}": {
			"get": operation("Read a staged blob (stream mode)", "Drive", data, merge(map[string]any{"200": map[string]any{"description": "bytes"}}, errorAnswers("401", "403", "404", "410")),
				map[string]any{"parameters": []any{pathParameter("sha256")}}),
			"put": operation("Push a blob (stream mode; Content-Length required)", "Drive", data, merge(map[string]any{"200": jsonAnswer("stored", typed("object"))}, errorAnswers("400", "401", "403", "410", "411", "413")),
				map[string]any{"parameters": []any{pathParameter("sha256")}, "requestBody": map[string]any{"required": true, "content": map[string]any{"application/octet-stream": map[string]any{"schema": map[string]any{"type": "string", "contentMediaType": "application/octet-stream"}}}}}),
		},
	}
	for _, verb := range []string{"stage", "upload", "commit", "pull", "materialize", "merge", "resolve", "pin"} {
		dataPaths["/drive/"+verb] = map[string]any{"post": operation("Drive: "+verb, "Drive", data,
			merge(map[string]any{"200": jsonAnswer(verb, typed("object"))}, errorAnswers("400", "401", "403", "409", "410", "413")),
			map[string]any{"requestBody": jsonBody(typed("object"))})}
	}
	for path, item := range dataPaths {
		// 502 UPSTREAM_UNCLEAR: the call reached the runner, its answer did not arrive (outcome unknown);
		// 503 UNAVAILABLE: nothing reached a runner
		for _, op := range item {
			for status, answer := range errorAnswers("502", "503") {
				op.(map[string]any)["responses"].(map[string]any)[status] = answer
			}
		}
		parameters := sandbox
		if len(path) > 7 && path[:7] == "/execs/" {
			parameters = execPath
		}
		item["parameters"] = parameters
		paths["/v1/sandboxes/{id}"+path] = item
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{"title": "Sandbox service", "version": version,
			"description": "Control plane with X-API-Key (sbk_<key id>_<secret>); data plane at the url of the create answer with Authorization: Bearer <sandbox token>. Errors: {error, message, requestId, …}."},
		"paths": paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{
				control: map[string]any{"type": "apiKey", "in": "header", "name": "X-API-Key"},
				data:    map[string]any{"type": "http", "scheme": "bearer", "bearerFormat": "JWT"},
			},
			"responses": map[string]any{"Error": jsonAnswer("error", ref("Error"))},
			"schemas": map[string]any{
				"Error": object(map[string]any{"error": typed("string"), "message": typed("string"), "requestId": typed("string")}, "error", "message"),
				"CreateRequest": object(map[string]any{
					"workspaceKey": map[string]any{"type": "string", "pattern": "^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$"}, "pool": typed("string"),
					"env": stringMap, "idleTimeoutSeconds": typed("integer"), "maxLifetimeSeconds": typed("integer"),
					"limits":   object(map[string]any{"memoryBytes": typed("integer"), "workspaceBytes": typed("integer"), "maxExecSeconds": typed("integer")}),
					"network":  object(map[string]any{"mode": map[string]any{"enum": []string{"none"}}}),
					"metadata": stringMap, "ifExists": map[string]any{"enum": []string{"return", "fail"}},
					"waitSeconds": typed("integer", "0-60: wait for a free runner, then 503 CAPACITY_EXHAUSTED"), "tokenTtlSeconds": typed("integer"),
				}, "workspaceKey"),
				"CreateAnswer": object(map[string]any{
					"sandboxId": typed("string"), "created": typed("boolean"), "state": typed("string"), "url": typed("string"),
					"token": typed("string"), "tokenExpiresAt": typed("string"), "createdAt": typed("string"), "expiresAt": typed("string"),
					"idleTimeoutSeconds": typed("integer"), "pool": typed("string"), "uid": typed("integer"), "workspaceKey": typed("string"),
					"workspace": typed("string"), "limits": typed("object"), "runner": ref("RunnerInfo"),
					"restoreState": map[string]any{"enum": []string{"none", "running", "done"}, "description": "none: nobody restored it yet (restore it yourself); running: wait; done: attach"},
				}, "sandboxId", "created", "url", "token", "tokenExpiresAt"),
				"Sandbox": object(map[string]any{
					"sandboxId": typed("string"), "workspaceKey": typed("string"), "state": typed("string"), "pool": typed("string"),
					"createdAt": typed("string"), "lastActivityAt": typed("string"), "expiresAt": typed("string"), "idleTimeoutSeconds": typed("integer"),
					"runningExecs": typed("integer"), "memory": typed("object"), "disk": typed("object"), "metadata": stringMap,
					"restoreState": map[string]any{"enum": []string{"none", "running", "done"}, "description": "none: nobody restored it yet (restore it yourself); running: wait; done: attach"},
				}, "sandboxId", "workspaceKey", "state"),
				"RunnerInfo": object(map[string]any{"apiVersion": typed("string"), "contractVersion": typed("string"), "toolkit": typed("string"),
					"imageConfigHash": typed("string"), "capabilities": object(map[string]any{"drive": typed("boolean"), "fuse": typed("boolean"), "transfer": typed("boolean")})}),
				"Exec": object(map[string]any{"execId": typed("string"), "state": map[string]any{"enum": []string{"running", "paused", "finished"}},
					"background": typed("boolean"), "startedAt": typed("string"), "result": typed("object")}, "execId", "state"),
			},
		},
	}
}
