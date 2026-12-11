<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxImageConfig;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerContract;
use DDD\Infrastructure\Exceptions\BadRequestException;
use DDD\Infrastructure\Libs\Config;
use DDD\Infrastructure\Services\DDDService;
use DDD\Infrastructure\Services\Service;
use Symfony\Component\Filesystem\Path;
use Symfony\Component\Yaml\Yaml;

/**
 * Renders a project's Kustomize overlay of the runner pool from `AI.Sandbox.runner.deploy` and `.network`: namespace,
 * replicas, image (the project's image tag when it has an image.yaml), CPU and memory limits, the workspace volume
 * size, the runtime class, the callers allowed on 8080 and, with a host allow-list, the egress proxy component. The
 * base is `deploy/k8s/base` of this package; the overlay references it by a relative path, so it is rendered into the
 * project (e.g. `deploy/sandbox/<stage>`) and applied from there.
 *
 * With `AI.Sandbox.runner.deploy.service.mode` `both` or `service` (the sandbox service) the runner
 * overlay adds the component `deploy/k8s/service-mode` (mode, public keys, internal port, broker-only policies) and a
 * second overlay `broker/` of `deploy/k8s/broker` (broker api+edge, transfer, Services, policies); see
 * renderServiceMode(). Apply both (broker first), and let the transfer pods into the drive service: the steps are
 * {@see buildApplySteps()}, the drive side's policy is the example `drive-ingress-from-transfer.example.yaml`.
 * Version 0.7 runs ONE broker replica (`strategy: Recreate` in the base); the renderer refuses more.
 */
class SandboxDeployRenderService extends Service
{
    /** @var string The workspace limit the runner enforces, as a share of the volume (ext4 metadata, the reserve) */
    public const float WORKSPACE_LIMIT_SHARE_OF_VOLUME = 0.9;

    /** The broker image of the module (roles api, edge and transfer in one binary) */
    public const string BROKER_IMAGE = 'ghcr.io/ddd-framework/ddd-agent-sandbox-broker';

    /** @var int Broker replicas 0.7 supports: one (several replicas bind a workspace key twice) */
    public const int BROKER_REPLICAS = 1;

    /** @var string The example policy of the drive side (not applied by the overlays: it belongs to the drive's namespace) */
    public const string DRIVE_INGRESS_EXAMPLE_FILE = 'drive-ingress-from-transfer.example.yaml';

    /** Runner API modes (RUNNER_API_MODE) */
    /** @var string[] the audiences of the service's signing keys (`broker keygen -audiences`), one public key file each */
    public const array KEY_AUDIENCES = ['data', 'internal', 'receipt', 'transfer', 'status'];

    /** @var string[] the audiences whose public keys the runner reads (RUNNER_<AUDIENCE>_PUBLIC_KEYS_FILE) */
    public const array RUNNER_KEY_AUDIENCES = ['data', 'internal', 'receipt', 'status'];

    /** The namespace of the binding ledger's ConfigMaps (deploy/k8s/broker-state) */
    public const string DEFAULT_LEDGER_NAMESPACE = 'sandbox-broker-state';

    public const string API_MODE_DIRECT = 'direct';
    public const string API_MODE_BOTH = 'both';
    public const string API_MODE_SERVICE = 'service';

    /** The package's deploy directory */
    public function getModuleDeployDirectory(): string
    {
        return dirname(__DIR__, 5) . '/deploy/k8s';
    }

    /**
     * The files of the overlay by their name relative to the overlay directory.
     *
     * @param string $overlayDirectory where the overlay will be written (for the relative path to the base)
     * @param string $imageRepository the image without tag (the project's registry path when it builds its own image)
     * @param string $imageTag
     * @return string[] content by file name
     * @throws BadRequestException
     */
    public function renderOverlayFiles(string $overlayDirectory, string $imageRepository, string $imageTag): array
    {
        $deployConfig = $this->readDeployConfig();
        $networkConfig = (array)(Config::get('AI.Sandbox.runner.network') ?? []);
        $namespaceName = (string)($deployConfig['namespace'] ?? 'sandbox');
        if (preg_match('/^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/', $namespaceName) !== 1) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.namespace is no namespace name: ' . $namespaceName);
        }
        $workspaceSizeLimit = (string)($deployConfig['workspaceSizeLimit'] ?? '4Gi');
        $workspaceLimitBytes = (int)floor(static::parseQuantityBytes($workspaceSizeLimit) * static::WORKSPACE_LIMIT_SHARE_OF_VOLUME);
        $baseDirectory = Path::makeRelative($this->getModuleDeployDirectory() . '/base', Path::canonicalize($overlayDirectory));
        $usesEgressProxy = ($networkConfig['mode'] ?? SandboxSessionRulesService::NETWORK_MODE_OFF) === SandboxSessionRulesService::NETWORK_MODE_ALLOW_LIST;
        $kustomization = [
            'apiVersion' => 'kustomize.config.k8s.io/v1beta1',
            'kind' => 'Kustomization',
            'namespace' => $namespaceName,
            'resources' => [$baseDirectory],
            'images' => [['name' => SandboxImageConfigService::BASE_IMAGE, 'newName' => $imageRepository, 'newTag' => $imageTag]],
            'patches' => [
                ['path' => 'runner-patch.yaml'],
                ['path' => 'network-policy-patch.yaml'],
                ['target' => ['kind' => 'Namespace', 'name' => 'sandbox'], 'patch' => Yaml::dump([['op' => 'replace', 'path' => '/metadata/name', 'value' => $namespaceName]])],
            ],
        ];
        $overlayFiles = [];
        if ($usesEgressProxy) {
            $kustomization['components'] = [Path::makeRelative($this->getModuleDeployDirectory() . '/egress-proxy', Path::canonicalize($overlayDirectory))];
            $kustomization['configMapGenerator'] = [['name' => 'sandbox-egress-proxy-config', 'behavior' => 'merge', 'files' => ['allowed-hosts.txt']]];
            $overlayFiles['allowed-hosts.txt'] = $this->renderAllowedHosts((array)($networkConfig['allowedHosts'] ?? []));
        }
        $runnerPatch = [
            'apiVersion' => 'apps/v1',
            'kind' => 'Deployment',
            'metadata' => ['name' => 'sandbox-runner'],
            'spec' => [
                'replicas' => (int)($deployConfig['replicas'] ?? 4),
                'template' => ['spec' => [
                    'runtimeClassName' => (string)($deployConfig['runtimeClassName'] ?? 'gvisor'),
                    'containers' => [[
                        'name' => 'runner',
                        'env' => [
                            ['name' => 'RUNNER_WORKSPACE_LIMIT_BYTES', 'value' => (string)$workspaceLimitBytes],
                            ['name' => 'RUNNER_MAX_PROCESSES', 'value' => (string)(int)($deployConfig['maxProcesses'] ?? 256)],
                            ['name' => 'RUNNER_SESSION_TZ', 'value' => (string)(Config::get('AI.Sandbox.runner.timezone') ?? 'UTC')],
                        ],
                        'resources' => ['limits' => ['cpu' => (string)($deployConfig['cpuLimit'] ?? '2'), 'memory' => (string)($deployConfig['memoryLimit'] ?? '4Gi')]],
                    ]],
                    'volumes' => [[
                        'name' => 'workspace',
                        'ephemeral' => ['volumeClaimTemplate' => ['spec' => ['resources' => ['requests' => ['storage' => $workspaceSizeLimit]]]]],
                    ]],
                ]],
            ],
        ];
        $networkPolicyPatch = [
            'apiVersion' => 'networking.k8s.io/v1',
            'kind' => 'NetworkPolicy',
            'metadata' => ['name' => 'sandbox-runner-isolation'],
            'spec' => ['ingress' => [[
                'from' => [[
                    'namespaceSelector' => ['matchLabels' => ['kubernetes.io/metadata.name' => (string)($deployConfig['callerNamespace'] ?? 'app')]],
                    'podSelector' => ['matchLabels' => (array)($deployConfig['callerPodLabels'] ?? ['app.kubernetes.io/name' => 'app'])],
                ]],
                'ports' => [['protocol' => 'TCP', 'port' => 8080]],
            ]]],
        ];
        $header = "# Rendered by app:agent-sandbox:render-deploy from config/app/AI/Sandbox/runner.php — do not edit, change the config\n";
        $serviceConfig = (array)($deployConfig['service'] ?? []);
        $apiMode = (string)($serviceConfig['mode'] ?? static::API_MODE_DIRECT);
        if (!in_array($apiMode, [static::API_MODE_DIRECT, static::API_MODE_BOTH, static::API_MODE_SERVICE], true)) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.mode must be direct, both or service: ' . $apiMode);
        }
        if ($apiMode !== static::API_MODE_DIRECT) {
            $serviceFiles = $this->renderServiceMode($overlayDirectory, $serviceConfig, $apiMode, $namespaceName, $header);
            $kustomization['components'] = array_merge(
                $kustomization['components'] ?? [],
                [Path::makeRelative($this->getModuleDeployDirectory() . '/service-mode', Path::canonicalize($overlayDirectory))]
            );
            $runnerKeyFiles = array_map(static fn (string $audience): string => $audience . '-public-keys.json', static::RUNNER_KEY_AUDIENCES);
            if (isset($serviceFiles['public-keys.json'])) {
                $runnerKeyFiles[] = 'public-keys.json';
            }
            $kustomization['configMapGenerator'] = array_merge(
                $kustomization['configMapGenerator'] ?? [],
                [['name' => 'sandbox-auth-public-keys', 'files' => $runnerKeyFiles]]
            );
            $kustomization['patches'][] = ['path' => 'service-mode-from-broker-patch.yaml'];
            $kustomization['patches'][] = ['path' => 'service-mode-to-transfer-patch.yaml'];
            $runnerPatch['spec']['template']['spec']['containers'][0]['env'][] = ['name' => 'RUNNER_API_MODE', 'value' => $apiMode];
            $runnerPatch['spec']['template']['spec']['containers'][0]['env'][] = ['name' => 'RUNNER_AUTH_ISSUER', 'value' => $serviceFiles['issuer']];
            if (isset($serviceFiles['public-keys.json'])) {
                // the upgrade window from 1.0: the runner also accepts the single key of the broker that still runs
                $runnerPatch['spec']['template']['spec']['containers'][0]['env'][] = ['name' => 'RUNNER_REQUIRE_BOUND_TOKENS', 'value' => '0'];
                $runnerPatch['spec']['template']['spec']['containers'][0]['env'][] = ['name' => 'RUNNER_AUTH_PUBLIC_KEYS_FILE', 'value' => '/etc/sandbox-auth/public-keys.json'];
            }
            if ($serviceFiles['transferHostAliases'] !== []) {
                $runnerPatch['spec']['template']['spec']['hostAliases'] = $serviceFiles['transferHostAliases'];
            }
            if ($apiMode === static::API_MODE_SERVICE) {
                // no direct caller any more: only the broker reaches the runners (service-mode component); the whole
                // rule list is empty (a rule with `from: []` would allow every source)
                $networkPolicyPatch['spec']['ingress'] = [];
            }
            unset($serviceFiles['issuer'], $serviceFiles['transferHostAliases']);
            $overlayFiles = array_merge($overlayFiles, $serviceFiles);
        }
        $overlayFiles['kustomization.yaml'] = $header . Yaml::dump($kustomization, 8, 2, Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK);
        $overlayFiles['runner-patch.yaml'] = $header . Yaml::dump($runnerPatch, 12, 2);
        // an empty rule list must stay a YAML list (`ingress: []`); Yaml::dump writes an empty array as a mapping `{ }`
        $overlayFiles['network-policy-patch.yaml'] = $header . Yaml::dump($networkPolicyPatch, 12, 2, $networkPolicyPatch['spec']['ingress'] === [] ? Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE : 0);
        ksort($overlayFiles);
        return $overlayFiles;
    }

    /**
     * The service-mode files: beside the runner overlay the public keys and two patches of the
     * service-mode component, and in `broker/` the broker's own overlay (namespace, image, replicas, tenant file,
     * public keys, network policies) and in `broker-state/` the ledger's namespace and RBAC. Secrets are referenced by
     * name only (`sandbox-signing-keys`,
     * `sandbox-drive-credentials`); Devops creates them from 1Password.
     *
     * Config `AI.Sandbox.runner.deploy.service`:
     * - `mode`: `direct` (nothing rendered), `both` (direct callers and the broker), `service` (the broker only)
     * - `brokerNamespace` (default `sandbox-broker`), `transferReplicas` (default 2); `brokerReplicas` only 1
     *   ({@see BROKER_REPLICAS})
     * - `brokerImage` (default the module image), `brokerTag` (default the package version), `brokerDigest`
     *   (`sha256:<64 hex>`, required: every manifest pins its image by digest; the tag is rendered beside it)
     * - `tenantsFile`: project path (relative to the project root) of the tenant file (key hashes only, never a
     *   plaintext key)
     * - `publicKeysDirectory`: project path of the folder with one public key set per audience,
     *   `<audience>-public-keys.json` for {@see KEY_AUDIENCES} (`broker keygen -audiences`)
     * - `legacyPublicKeysFile` (optional, the upgrade from 1.0 only): the single public key set of the broker that still
     *   runs; the runners then also accept it and do not yet require bound tokens. Remove it once the new broker runs
     * - `ledgerNamespace` (default {@see DEFAULT_LEDGER_NAMESPACE}): the namespace of the ledger ConfigMaps, rendered
     *   into `broker-state/`
     * - `kubernetesApiCidrs` (default `0.0.0.0/0`): the API server's addresses the broker may reach (ports 443, 6443)
     * - `callers`: list of `{namespace, podLabels}` allowed on the broker's 8080 (the ingress pods, or the
     *   application pods while the broker is reached in-cluster); default the runner's callers
     * - `driveUpstreams`: list of `{namespace, podLabels?, port}` the transfer role may reach
     * - `transferClusterIP`: a fixed ClusterIP for `sandbox-transfer`, required: the runners have no DNS and reach
     *   the transfer only by this address (host alias of its name)
     *
     * @param array<string, mixed> $serviceConfig
     * @return array<string, mixed> files by name, plus `issuer` and `transferHostAliases` for the runner patch
     * @throws BadRequestException
     */
    protected function renderServiceMode(string $overlayDirectory, array $serviceConfig, string $apiMode, string $runnerNamespace, string $header): array
    {
        $deployConfig = $this->readDeployConfig();
        $brokerNamespace = (string)($serviceConfig['brokerNamespace'] ?? 'sandbox-broker');
        if (preg_match('/^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/', $brokerNamespace) !== 1 || $brokerNamespace === $runnerNamespace) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.brokerNamespace must be a namespace name other than the runners\': ' . $brokerNamespace);
        }
        $tenantsContent = $this->readProjectFile((string)($serviceConfig['tenantsFile'] ?? ''), 'tenantsFile');
        if (preg_match('/sbk_[a-z0-9]{12}_[A-Za-z0-9_-]{43}/', $tenantsContent) === 1) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.tenantsFile holds a plaintext API key: only its sha256 belongs there');
        }
        $tenants = Yaml::parse($tenantsContent);
        if (!is_array($tenants) || !is_array($tenants['tenants'] ?? null) || $tenants['tenants'] === [] || !is_string($tenants['issuer'] ?? null)) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.tenantsFile must name an issuer and at least one tenant');
        }
        if (isset($serviceConfig['publicKeysFile']) && !isset($serviceConfig['publicKeysDirectory'])) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.publicKeysFile is the single key of 1.0: since 1.1 the service signs per audience; set publicKeysDirectory (broker keygen -audiences) and, for the upgrade window only, legacyPublicKeysFile');
        }
        $publicKeysDirectory = trim((string)($serviceConfig['publicKeysDirectory'] ?? ''), '/');
        if ($publicKeysDirectory === '') {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.publicKeysDirectory is required: the folder with <audience>-public-keys.json for ' . implode(', ', static::KEY_AUDIENCES));
        }
        $publicKeysContentByFile = [];
        foreach (static::KEY_AUDIENCES as $audience) {
            $fileName = $audience . '-public-keys.json';
            $publicKeysContentByFile[$fileName] = $this->readPublicKeySet($publicKeysDirectory . '/' . $fileName, 'publicKeysDirectory');
        }
        $legacyPublicKeysContent = isset($serviceConfig['legacyPublicKeysFile'])
            ? $this->readPublicKeySet((string)$serviceConfig['legacyPublicKeysFile'], 'legacyPublicKeysFile')
            : null;
        $ledgerNamespace = (string)($serviceConfig['ledgerNamespace'] ?? static::DEFAULT_LEDGER_NAMESPACE);
        if (preg_match('/^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/', $ledgerNamespace) !== 1 || in_array($ledgerNamespace, [$brokerNamespace, $runnerNamespace], true)) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.ledgerNamespace must be a namespace of its own: ' . $ledgerNamespace);
        }
        $kubernetesApiCidrs = array_values(array_map('strval', (array)($serviceConfig['kubernetesApiCidrs'] ?? ['0.0.0.0/0'])));
        foreach ($kubernetesApiCidrs as $kubernetesApiCidr) {
            if (preg_match('#^[0-9a-fA-F.:]+/\d{1,3}$#', $kubernetesApiCidr) !== 1) {
                throw new BadRequestException('AI.Sandbox.runner.deploy.service.kubernetesApiCidrs must be CIDRs: ' . $kubernetesApiCidr);
            }
        }
        $brokerDigest = $serviceConfig['brokerDigest'] ?? null;
        if (!is_string($brokerDigest) || preg_match('/^sha256:[a-f0-9]{64}$/', $brokerDigest) !== 1) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.brokerDigest is required as sha256:<64 hex>: every manifest pins its image by digest');
        }
        $brokerReplicas = (int)($serviceConfig['brokerReplicas'] ?? static::BROKER_REPLICAS);
        if ($brokerReplicas !== static::BROKER_REPLICAS) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.brokerReplicas: version 0.7 runs exactly one broker replica (strategy Recreate); more would bind one workspace key twice');
        }
        $transferClusterIP = $serviceConfig['transferClusterIP'] ?? null;
        if (!is_string($transferClusterIP) || filter_var($transferClusterIP, FILTER_VALIDATE_IP) === false) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.transferClusterIP is required as an address in mode both or service: the runners have no DNS and reach the transfer only by it');
        }
        $transferHost = 'sandbox-transfer.' . $brokerNamespace . '.svc';
        $callers = (array)($serviceConfig['callers'] ?? [[
            'namespace' => (string)($deployConfig['callerNamespace'] ?? 'app'),
            'podLabels' => (array)($deployConfig['callerPodLabels'] ?? ['app.kubernetes.io/name' => 'app']),
        ]]);
        $driveUpstreams = (array)($serviceConfig['driveUpstreams'] ?? []);
        if ($driveUpstreams === []) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.driveUpstreams must name the drive services the transfer role may reach');
        }
        $runnerPeer = static fn (string $name): array => [
            'namespaceSelector' => ['matchLabels' => ['kubernetes.io/metadata.name' => $runnerNamespace]],
            'podSelector' => ['matchLabels' => ['app.kubernetes.io/name' => $name]],
        ];
        $brokerPeer = static fn (string $name): array => [
            'namespaceSelector' => ['matchLabels' => ['kubernetes.io/metadata.name' => $brokerNamespace]],
            'podSelector' => ['matchLabels' => ['app.kubernetes.io/name' => $name]],
        ];
        $dnsRule = [
            'to' => [['namespaceSelector' => ['matchLabels' => ['kubernetes.io/metadata.name' => 'kube-system']], 'podSelector' => ['matchLabels' => ['k8s-app' => 'kube-dns']]]],
            'ports' => [['protocol' => 'UDP', 'port' => 53], ['protocol' => 'TCP', 'port' => 53]],
        ];
        $files = [];
        foreach (static::RUNNER_KEY_AUDIENCES as $audience) {
            $files[$audience . '-public-keys.json'] = $publicKeysContentByFile[$audience . '-public-keys.json'];
        }
        if ($legacyPublicKeysContent !== null) {
            $files['public-keys.json'] = $legacyPublicKeysContent;
        }
        $files['service-mode-from-broker-patch.yaml'] = $header . Yaml::dump([
            'apiVersion' => 'networking.k8s.io/v1', 'kind' => 'NetworkPolicy', 'metadata' => ['name' => 'sandbox-runner-from-broker'],
            'spec' => ['ingress' => [['from' => [$brokerPeer('sandbox-broker')], 'ports' => [['protocol' => 'TCP', 'port' => 8080], ['protocol' => 'TCP', 'port' => 8081]]]]],
        ], 12, 2);
        $files['service-mode-to-transfer-patch.yaml'] = $header . Yaml::dump([
            'apiVersion' => 'networking.k8s.io/v1', 'kind' => 'NetworkPolicy', 'metadata' => ['name' => 'sandbox-runner-to-transfer'],
            'spec' => ['egress' => [['to' => [$brokerPeer('sandbox-transfer')], 'ports' => [['protocol' => 'TCP', 'port' => 8080]]]]],
        ], 12, 2);

        $brokerOverlayDirectory = $overlayDirectory . '/broker';
        $image = [
            'name' => static::BROKER_IMAGE,
            'newName' => (string)($serviceConfig['brokerImage'] ?? static::BROKER_IMAGE),
            'newTag' => (string)($serviceConfig['brokerTag'] ?? SandboxRunnerContract::CONTRACT_VERSION),
            'digest' => $brokerDigest,
        ];
        $brokerKustomization = [
            'apiVersion' => 'kustomize.config.k8s.io/v1beta1',
            'kind' => 'Kustomization',
            'namespace' => $brokerNamespace,
            'resources' => [Path::makeRelative($this->getModuleDeployDirectory() . '/broker', Path::canonicalize($brokerOverlayDirectory))],
            'images' => [$image],
            'configMapGenerator' => [
                ['name' => 'sandbox-broker-tenants', 'behavior' => 'replace', 'files' => ['tenants.yaml']],
                ['name' => 'sandbox-auth-public-keys', 'behavior' => 'replace', 'files' => array_keys($publicKeysContentByFile)],
            ],
            'patches' => [
                ['path' => 'broker-patch.yaml'],
                ['path' => 'transfer-patch.yaml'],
                ['path' => 'broker-network-policy-patch.yaml'],
                ['path' => 'transfer-network-policy-patch.yaml'],
                ['target' => ['kind' => 'Namespace', 'name' => 'sandbox-broker'], 'patch' => Yaml::dump([['op' => 'replace', 'path' => '/metadata/name', 'value' => $brokerNamespace]])],
            ],
        ];
        $brokerKustomization['patches'][] = ['path' => 'transfer-service-patch.yaml'];
        $files['broker/transfer-service-patch.yaml'] = $header . Yaml::dump([
            'apiVersion' => 'v1', 'kind' => 'Service', 'metadata' => ['name' => 'sandbox-transfer'],
            'spec' => ['clusterIP' => $transferClusterIP],
        ], 12, 2);
        $files['broker/kustomization.yaml'] = $header . "# One broker replica (0.7): the base sets replicas 1 and strategy Recreate\n" . Yaml::dump($brokerKustomization, 8, 2, Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK);
        $files['broker/tenants.yaml'] = $tenantsContent;
        foreach ($publicKeysContentByFile as $fileName => $publicKeysContent) {
            $files['broker/' . $fileName] = $publicKeysContent;
        }
        $files['broker/broker-patch.yaml'] = $header . Yaml::dump([
            'apiVersion' => 'apps/v1', 'kind' => 'Deployment', 'metadata' => ['name' => 'sandbox-broker'],
            'spec' => [
                'replicas' => static::BROKER_REPLICAS,
                'template' => ['spec' => ['containers' => [[
                    'name' => 'broker',
                    'env' => [
                        ['name' => 'BROKER_TRANSFER_URL', 'value' => 'http://' . $transferHost . ':8080'],
                        ['name' => 'BROKER_LEDGER_NAMESPACE', 'value' => $ledgerNamespace],
                    ],
                ]]]],
            ],
        ], 12, 2);
        $files['broker/transfer-patch.yaml'] = $header . Yaml::dump([
            'apiVersion' => 'apps/v1', 'kind' => 'Deployment', 'metadata' => ['name' => 'sandbox-transfer'],
            'spec' => [
                'replicas' => (int)($serviceConfig['transferReplicas'] ?? 2),
                'template' => ['spec' => ['containers' => [[
                    'name' => 'transfer',
                    'env' => [['name' => 'BROKER_API_URL', 'value' => 'http://sandbox-broker.' . $brokerNamespace . '.svc:8080']],
                ]]]],
            ],
        ], 12, 2);
        $callerPeers = [];
        foreach ($callers as $caller) {
            $callerPeers[] = [
                'namespaceSelector' => ['matchLabels' => ['kubernetes.io/metadata.name' => (string)($caller['namespace'] ?? '')]],
                'podSelector' => ['matchLabels' => (array)($caller['podLabels'] ?? [])],
            ];
        }
        $files['broker/broker-network-policy-patch.yaml'] = $header . Yaml::dump([
            'apiVersion' => 'networking.k8s.io/v1', 'kind' => 'NetworkPolicy', 'metadata' => ['name' => 'sandbox-broker'],
            'spec' => [
                'ingress' => [
                    ['from' => $callerPeers, 'ports' => [['protocol' => 'TCP', 'port' => 8080]]],
                    // the transfer pods read the bindings feed
                    ['from' => [['podSelector' => ['matchLabels' => ['app.kubernetes.io/name' => 'sandbox-transfer']]]], 'ports' => [['protocol' => 'TCP', 'port' => 8080]]],
                ],
                'egress' => [
                    ['to' => [$runnerPeer('sandbox-runner')], 'ports' => [['protocol' => 'TCP', 'port' => 8080], ['protocol' => 'TCP', 'port' => 8081]]],
                    // the Kubernetes API: the ledger ConfigMaps
                    [
                        'to' => array_map(static fn (string $cidr): array => ['ipBlock' => ['cidr' => $cidr]], $kubernetesApiCidrs),
                        'ports' => [['protocol' => 'TCP', 'port' => 443], ['protocol' => 'TCP', 'port' => 6443]],
                    ],
                    $dnsRule,
                ],
            ],
        ], 12, 2);
        $driveRules = [];
        foreach ($driveUpstreams as $driveUpstream) {
            $peer = ['namespaceSelector' => ['matchLabels' => ['kubernetes.io/metadata.name' => (string)($driveUpstream['namespace'] ?? '')]]];
            if (!empty($driveUpstream['podLabels'])) {
                $peer['podSelector'] = ['matchLabels' => (array)$driveUpstream['podLabels']];
            }
            $driveRules[] = ['to' => [$peer], 'ports' => [['protocol' => 'TCP', 'port' => (int)($driveUpstream['port'] ?? 8080)]]];
        }
        $files['broker/transfer-network-policy-patch.yaml'] = $header . Yaml::dump([
            'apiVersion' => 'networking.k8s.io/v1', 'kind' => 'NetworkPolicy', 'metadata' => ['name' => 'sandbox-transfer'],
            'spec' => [
                'ingress' => [['from' => [$runnerPeer('sandbox-runner')], 'ports' => [['protocol' => 'TCP', 'port' => 8080]]]],
                'egress' => array_merge($driveRules, [
                    // the bindings feed of the broker
                    ['to' => [['podSelector' => ['matchLabels' => ['app.kubernetes.io/name' => 'sandbox-broker']]]], 'ports' => [['protocol' => 'TCP', 'port' => 8080]]],
                    $dnsRule,
                ]),
            ],
        ], 12, 2);
        $files['broker-state/kustomization.yaml'] = $header . Yaml::dump([
            'apiVersion' => 'kustomize.config.k8s.io/v1beta1',
            'kind' => 'Kustomization',
            'namespace' => $ledgerNamespace,
            'resources' => [Path::makeRelative($this->getModuleDeployDirectory() . '/broker-state', Path::canonicalize($overlayDirectory . '/broker-state'))],
            'patches' => [
                ['target' => ['kind' => 'Namespace', 'name' => static::DEFAULT_LEDGER_NAMESPACE], 'patch' => Yaml::dump([['op' => 'replace', 'path' => '/metadata/name', 'value' => $ledgerNamespace]])],
                ['target' => ['kind' => 'RoleBinding', 'name' => 'sandbox-ledger-writer'], 'patch' => Yaml::dump([['op' => 'replace', 'path' => '/subjects/0/namespace', 'value' => $brokerNamespace]])],
            ],
        ], 8, 2, Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK);
        $files[static::DRIVE_INGRESS_EXAMPLE_FILE] = $this->renderDriveIngressExample($driveUpstreams, $brokerNamespace, $header);
        $files['issuer'] = (string)$tenants['issuer'];
        $files['transferHostAliases'] = [['ip' => $transferClusterIP, 'hostnames' => [$transferHost, 'sandbox-transfer']]];
        return $files;
    }

    /**
     * Reads a public key set of the project (`{"keys": [{"kid", "x" or "publicKey"}]}`, no private part).
     *
     * @param string $projectPath
     * @param string $settingName the setting that names it (for the refusal)
     * @return string the file's content
     * @throws BadRequestException
     */
    protected function readPublicKeySet(string $projectPath, string $settingName): string
    {
        $publicKeysContent = $this->readProjectFile($projectPath, $settingName);
        $publicKeys = json_decode($publicKeysContent, true);
        if (!is_array($publicKeys) || !is_array($publicKeys['keys'] ?? null) || $publicKeys['keys'] === []) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.' . $settingName . ': ' . $projectPath . ' must be {"keys": [{"kid", "x" or "publicKey"}]}');
        }
        foreach ($publicKeys['keys'] as $publicKey) {
            if (!is_array($publicKey) || !isset($publicKey['kid']) || isset($publicKey['d'])) {
                throw new BadRequestException('AI.Sandbox.runner.deploy.service.' . $settingName . ': ' . $projectPath . ': every key needs a kid and no private part');
            }
        }
        return $publicKeysContent;
    }

    /**
     * The drive side's policy that lets the transfer pods in (one per drive upstream, in the drive's namespace). Not
     * part of either overlay: it belongs to the drive's namespace and is applied only where the drive pods are already
     * isolated by an ingress policy (there a policy is additive). Where no policy selects them yet, applying it would
     * isolate them and cut every other caller off: adapt it into the drive's own policy instead. Name the drive's web
     * pods in `driveUpstreams[].podLabels`, e.g. `app: clouddrive-server`, `role: web`.
     *
     * @param array<int, mixed> $driveUpstreams
     * @param string $brokerNamespace
     * @param string $header
     * @return string
     */
    protected function renderDriveIngressExample(array $driveUpstreams, string $brokerNamespace, string $header): string
    {
        $documents = [];
        foreach ($driveUpstreams as $driveUpstream) {
            $podLabels = (array)($driveUpstream['podLabels'] ?? []);
            $documents[] = Yaml::dump([
                'apiVersion' => 'networking.k8s.io/v1',
                'kind' => 'NetworkPolicy',
                'metadata' => ['name' => 'allow-sandbox-transfer', 'namespace' => (string)($driveUpstream['namespace'] ?? '')],
                'spec' => [
                    'podSelector' => $podLabels !== [] ? ['matchLabels' => $podLabels] : new \ArrayObject(),
                    'policyTypes' => ['Ingress'],
                    'ingress' => [[
                        'from' => [[
                            'namespaceSelector' => ['matchLabels' => ['kubernetes.io/metadata.name' => $brokerNamespace]],
                            'podSelector' => ['matchLabels' => ['app.kubernetes.io/name' => 'sandbox-transfer']],
                        ]],
                        'ports' => [['protocol' => 'TCP', 'port' => (int)($driveUpstream['port'] ?? 8080)]],
                    ]],
                ],
            ], 12, 2, Yaml::DUMP_OBJECT_AS_MAP);
        }
        return $header
            . "# EXAMPLE for the drive side: lets the sandbox-transfer pods reach the drive service. Apply it only where an\n"
            . "# ingress policy already isolates the drive pods (policies add up); where none does, applying it would cut every\n"
            . "# other caller off: merge the rule into the drive's own policy instead.\n"
            . implode("---\n", $documents);
    }

    /**
     * The steps that install the rendered overlays, in order (the command prints them).
     *
     * @param string $overlayFolder the overlay folder as the operator names it (relative to the project root)
     * @return string[]
     * @throws BadRequestException an unknown mode
     */
    public function buildApplySteps(string $overlayFolder): array
    {
        $apiMode = (string)(((array)($this->readDeployConfig()['service'] ?? []))['mode'] ?? static::API_MODE_DIRECT);
        if (!in_array($apiMode, [static::API_MODE_DIRECT, static::API_MODE_BOTH, static::API_MODE_SERVICE], true)) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.mode must be direct, both or service: ' . $apiMode);
        }
        if ($apiMode === static::API_MODE_DIRECT) {
            return ['kubectl apply -k ' . $overlayFolder];
        }
        return [
            'kubectl apply -k ' . $overlayFolder . '/broker-state   (the binding ledger\'s namespace and RBAC; before the broker)',
            'kubectl apply -k ' . $overlayFolder . '/broker   (broker and transfer, one broker replica; Secret sandbox-signing-keys first)',
            'kubectl apply -k ' . $overlayFolder . '   (runner pool in mode ' . $apiMode . ')',
            'let the transfer pods into the drive service: adapt and apply ' . $overlayFolder . '/' . static::DRIVE_INGRESS_EXAMPLE_FILE
                . ' (drive pods e.g. app: clouddrive-server, role: web); without it the drive refuses the transfer',
        ];
    }

    /**
     * `AI.Sandbox.runner.deploy` (a seam for tests).
     *
     * @return array<string, mixed>
     */
    protected function readDeployConfig(): array
    {
        return (array)(Config::get('AI.Sandbox.runner.deploy') ?? []);
    }

    /**
     * A file of the project (relative to its root) the service-mode overlay copies.
     *
     * @throws BadRequestException
     */
    protected function readProjectFile(string $relativePath, string $settingName): string
    {
        if ($relativePath === '') {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.' . $settingName . ' is required in mode both or service');
        }
        $path = Path::isAbsolute($relativePath) ? $relativePath : $this->getProjectRootDirectory() . '/' . $relativePath;
        if (!is_file($path)) {
            throw new BadRequestException('AI.Sandbox.runner.deploy.service.' . $settingName . ' does not exist: ' . $relativePath);
        }
        return (string)file_get_contents($path);
    }

    /** The project root the service-mode file paths are relative to */
    protected function getProjectRootDirectory(): string
    {
        return DDDService::instance()->getRootDir();
    }

    /**
     * The image the overlay deploys: the module's image, or the project's when it has an image.yaml.
     *
     * @param SandboxImageConfig|null $sandboxImageConfig
     * @param string|null $projectImageRepository the registry path of the project's image
     * @return string
     */
    public function buildImageRepository(?SandboxImageConfig $sandboxImageConfig, ?string $projectImageRepository): string
    {
        return $sandboxImageConfig !== null && $projectImageRepository !== null && $projectImageRepository !== ''
            ? $projectImageRepository
            : SandboxImageConfigService::BASE_IMAGE;
    }

    /**
     * @param array<int, mixed> $allowedHosts
     * @return string one anchored expression per host
     * @throws BadRequestException
     */
    protected function renderAllowedHosts(array $allowedHosts): string
    {
        $lines = ['# rendered from AI.Sandbox.runner.network.allowedHosts'];
        foreach ($allowedHosts as $allowedHost) {
            if (!is_string($allowedHost) || preg_match('/^(\*\.)?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$/i', $allowedHost) !== 1) {
                throw new BadRequestException('AI.Sandbox.runner.network.allowedHosts: ' . json_encode($allowedHost) . ' is no host name');
            }
            $lines[] = str_starts_with($allowedHost, '*.')
                ? '(^|\.)' . preg_quote(substr($allowedHost, 2), '/') . '$'
                : '^' . preg_quote($allowedHost, '/') . '$';
        }
        return implode("\n", $lines) . "\n";
    }

    /**
     * Bytes of a Kubernetes quantity (`4Gi`, `500Mi`, `2G`, `1000`).
     */
    public static function parseQuantityBytes(string $quantity): int
    {
        if (preg_match('/^(\d+(?:\.\d+)?)(Ki|Mi|Gi|Ti|k|M|G|T)?$/', trim($quantity), $matches) !== 1) {
            return 0;
        }
        $multipliers = ['' => 1, 'Ki' => 1024, 'Mi' => 1024 ** 2, 'Gi' => 1024 ** 3, 'Ti' => 1024 ** 4, 'k' => 1000, 'M' => 1000 ** 2, 'G' => 1000 ** 3, 'T' => 1000 ** 4];
        return (int)round((float)$matches[1] * $multipliers[$matches[2] ?? '']);
    }
}
