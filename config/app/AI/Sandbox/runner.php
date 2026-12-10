<?php

declare(strict_types=1);

/**
 * Agent sandbox module: the runner pods (image `ghcr.io/ddd-framework/ddd-agent-sandbox-runner`, built from `runner/` of
 * the module's repository; contract in runner/README.md, checked by `app:agent-sandbox:check-runner`).
 *
 * A config file replaces the module's default file as a whole: keep every key.
 */
return [
    // whether the sandbox may be used (tools, admin actions); a setting (a value per stage in a stage file)
    'enabled' => false,
    // the headless Service of the runner pods (one A record per pod), or one address; platform values: the env
    // variables below replace them when set
    'host' => null,
    'hostEnv' => 'AI_SANDBOX_RUNNER_HOST',
    'port' => 8080,
    'portEnv' => 'AI_SANDBOX_RUNNER_PORT',
    // how new sessions reach a runner: 'direct' (the pods of `host` / `pools`, pod address pinned per session) or
    // 'service' (the sandbox service API v1 below: API key for the control plane, a token per sandbox for the data
    // plane). A live session keeps the transport it was claimed over until it ends, so switching back is the rollback.
    'transport' => 'direct',
    // the sandbox service (transport 'service'); `url`, `apiKey` and `extraHeaders` are replaced by their env variables
    // when those are set, the other keys are settings
    'service' => [
        // the control-plane base URL, e.g. https://sandbox.example.com (create answers carry each sandbox's data URL)
        'url' => null,
        'urlEnv' => 'AI_SANDBOX_SERVICE_URL',
        // the application's API key (sbk_<keyId>_<secret>); from the secret store only, never committed
        'apiKey' => null,
        'apiKeyEnv' => 'AI_SANDBOX_SERVICE_API_KEY',
        // the pool to create in; null = the tenant's default pool (a named pool of the workspace rules wins)
        'pool' => null,
        // headers of a gateway in front, sent with every call, e.g. ['X-Gateway-Token' => '…']; the env variable
        // holds a JSON object ({"X-Gateway-Token": "…"})
        'extraHeaders' => [],
        'extraHeadersEnv' => 'AI_SANDBOX_SERVICE_EXTRA_HEADERS',
        // the longest wait of one call on the service (create waiting for a pod, command start, one events poll),
        // 0–60; behind a gateway that cuts after 10 s use 8
        'waitSeconds' => 25,
        // the lifetime asked for a sandbox token; null = the service's default (1 h)
        'tokenTtlSeconds' => null,
    ],
    // further pools (another image or other hard limits), chosen per workspace by SandboxSessionRulesService:
    // ['reports' => ['host' => 'sandbox-runner-reports.sandbox.svc.cluster.local', 'port' => 8080]]
    'pools' => [],
    // the cache group every process of a workspace shares (sessions, marks, locks); must be shared across hosts
    'cacheGroup' => 'redis',
    // TZ of every session shell and the time zone of the dates the agent reads
    'timezone' => 'UTC',
    // the longest timeout of a foreground command and of a background job (the runner caps them as well)
    'maxCommandTimeoutSeconds' => 600,
    'maxJobTimeoutSeconds' => 3600,
    'allowBackgroundJobs' => true,
    // network inside the sandbox: 'off' (default; the NetworkPolicy lets nothing out) or 'allowList' (HTTP(S)_PROXY of
    // every session points to the egress proxy of deploy/k8s/egress-proxy, which lets only `allowedHosts` through)
    'network' => [
        'mode' => 'off',
        'egressProxyUrl' => 'http://sandbox-egress-proxy.sandbox.svc.cluster.local:3128',
        'allowedHosts' => [],
    ],
    // one line the state note shows about the toolkit (e.g. what the project's image adds); null = none
    'toolkitNote' => null,
    // the runner deployment app:agent-sandbox:render-deploy renders (deploy/k8s/ of the module + this patch)
    'deploy' => [
        'namespace' => 'sandbox',
        'replicas' => 4,
        'image' => null,
        'cpuLimit' => '2',
        'memoryLimit' => '4Gi',
        'workspaceSizeLimit' => '4Gi',
        'maxProcesses' => 256,
        'runtimeClassName' => 'gvisor',
        // namespace and pod labels of the application pods that may call the runner on 8080
        'callerNamespace' => 'app',
        'callerPodLabels' => ['app.kubernetes.io/name' => 'app'],
    ],
];
