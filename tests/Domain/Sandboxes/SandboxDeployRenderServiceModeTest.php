<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerContract;
use DDD\Domain\AI\Services\Sandboxes\SandboxDeployRenderService;
use DDD\Infrastructure\Exceptions\BadRequestException;
use PHPUnit\Framework\TestCase;
use Symfony\Component\Yaml\Yaml;

/** The service-mode part of the deploy renderer: runner component, broker overlay, refusals. */
class SandboxDeployRenderServiceModeTest extends TestCase
{
    protected string $projectDirectory;

    protected function setUp(): void
    {
        $this->projectDirectory = sys_get_temp_dir() . '/sandbox-render-' . bin2hex(random_bytes(4));
        mkdir($this->projectDirectory . '/deploy/sandbox/dev', 0755, true);
        file_put_contents($this->projectDirectory . '/deploy/sandbox/dev/tenants.yaml', <<<'YAML'
            apiVersion: v1
            issuer: sandbox.dev.example
            pools:
              default: {service: sandbox-runner.sandbox-dev.svc.cluster.local, runtimeClass: gvisor}
            tenants:
              - id: example
                keys:
                  - {id: k7f3a9c2d1e0, sha256: 0000000000000000000000000000000000000000000000000000000000000000, scopes: [sandboxes:create]}
                pools: [default]
                drive: {upstream: "http://clouddrive-server.drive-dev.svc:8080", hostId: example-dev, credentialFile: /secrets/drive/example}
            YAML);
        mkdir($this->projectDirectory . '/deploy/sandbox/dev/keys');
        foreach (SandboxDeployRenderService::KEY_AUDIENCES as $audience) {
            file_put_contents($this->projectDirectory . '/deploy/sandbox/dev/keys/' . $audience . '-public-keys.json', '{"keys": [{"kid": "dev-' . $audience . '", "x": "AAAA"}]}');
        }
        file_put_contents($this->projectDirectory . '/deploy/sandbox/dev/public-keys.json', '{"keys": [{"kid": "dev-1", "x": "AAAA"}]}');
    }

    protected function tearDown(): void
    {
        exec('rm -rf ' . escapeshellarg($this->projectDirectory));
    }

    /** @param array<string, mixed> $service */
    protected function buildRenderer(array $service): SandboxDeployRenderService
    {
        $deployConfig = [
            'namespace' => 'sandbox-dev',
            'callerNamespace' => 'app',
            'callerPodLabels' => ['app' => 'app'],
            'service' => $service + [
                'tenantsFile' => 'deploy/sandbox/dev/tenants.yaml',
                'publicKeysDirectory' => 'deploy/sandbox/dev/keys',
                'driveUpstreams' => [['namespace' => 'drive-dev', 'podLabels' => ['app' => 'clouddrive-server', 'role' => 'web'], 'port' => 8080]],
                'brokerDigest' => 'sha256:' . str_repeat('cd', 32),
                'transferClusterIP' => '10.53.200.81',
            ],
        ];
        $projectDirectory = $this->projectDirectory;
        return new class ($deployConfig, $projectDirectory) extends SandboxDeployRenderService {
            /** @param array<string, mixed> $deployConfig */
            public function __construct(protected array $deployConfig, protected string $projectDirectory)
            {
            }

            protected function readDeployConfig(): array
            {
                return $this->deployConfig;
            }

            protected function getProjectRootDirectory(): string
            {
                return $this->projectDirectory;
            }
        };
    }

    public function testModeBothAddsTheComponentKeepsDirectCallersAndRendersTheBroker(): void
    {
        $overlayDirectory = $this->projectDirectory . '/deploy/sandbox/dev';
        $files = $this->buildRenderer(['mode' => 'both', 'transferClusterIP' => '10.53.200.81'])
            ->renderOverlayFiles($overlayDirectory, 'ghcr.io/ddd-framework/ddd-agent-sandbox-runner', '0.7.0-full');
        $kustomization = Yaml::parse($files['kustomization.yaml']);
        self::assertStringEndsWith('deploy/k8s/service-mode', $kustomization['components'][0]);
        $runnerPatch = Yaml::parse($files['runner-patch.yaml']);
        $environment = array_column($runnerPatch['spec']['template']['spec']['containers'][0]['env'], 'value', 'name');
        self::assertSame('both', $environment['RUNNER_API_MODE']);
        self::assertSame('sandbox.dev.example', $environment['RUNNER_AUTH_ISSUER']);
        self::assertSame('10.53.200.81', $runnerPatch['spec']['template']['spec']['hostAliases'][0]['ip']);
        $networkPolicyPatch = Yaml::parse($files['network-policy-patch.yaml']);
        self::assertNotSame([], $networkPolicyPatch['spec']['ingress'], 'mode both keeps the direct callers');

        $brokerKustomization = Yaml::parse(preg_replace('/^#.*\n/m', '', $files['broker/kustomization.yaml']));
        self::assertSame('sandbox-broker', $brokerKustomization['namespace']);
        self::assertStringEndsWith('deploy/k8s/broker', $brokerKustomization['resources'][0]);
        self::assertSame(SandboxRunnerContract::CONTRACT_VERSION, $brokerKustomization['images'][0]['newTag'], 'the version beside the digest');
        self::assertSame('sha256:' . str_repeat('cd', 32), $brokerKustomization['images'][0]['digest']);
        $brokerPatch = Yaml::parse($files['broker/broker-patch.yaml']);
        self::assertSame('http://sandbox-transfer.sandbox-broker.svc:8080', $brokerPatch['spec']['template']['spec']['containers'][0]['env'][0]['value']);
        self::assertSame('10.53.200.81', Yaml::parse($files['broker/transfer-service-patch.yaml'])['spec']['clusterIP']);
        $transferPolicy = Yaml::parse($files['broker/transfer-network-policy-patch.yaml']);
        self::assertSame('drive-dev', $transferPolicy['spec']['egress'][0]['to'][0]['namespaceSelector']['matchLabels']['kubernetes.io/metadata.name']);
        self::assertSame('sandbox-dev', $transferPolicy['spec']['ingress'][0]['from'][0]['namespaceSelector']['matchLabels']['kubernetes.io/metadata.name']);
        $brokerPolicy = Yaml::parse($files['broker/broker-network-policy-patch.yaml']);
        self::assertSame(['app' => 'app'], $brokerPolicy['spec']['ingress'][0]['from'][0]['podSelector']['matchLabels']);
        foreach (SandboxDeployRenderService::RUNNER_KEY_AUDIENCES as $audience) {
            self::assertSame($files[$audience . '-public-keys.json'], $files['broker/' . $audience . '-public-keys.json']);
        }
        self::assertArrayHasKey('broker/transfer-public-keys.json', $files);
        self::assertArrayNotHasKey('transfer-public-keys.json', $files, 'the runner verifies no transfer token');
        self::assertArrayNotHasKey('public-keys.json', $files, 'the single key of 1.0 only in the upgrade window');
        self::assertSame(['data-public-keys.json', 'internal-public-keys.json', 'receipt-public-keys.json', 'status-public-keys.json'],
            $kustomization['configMapGenerator'][0]['files']);
        self::assertArrayNotHasKey('RUNNER_REQUIRE_BOUND_TOKENS', $environment, 'the component requires bound tokens');
        $brokerEnvironment = array_column(Yaml::parse($files['broker/broker-patch.yaml'])['spec']['template']['spec']['containers'][0]['env'], 'value', 'name');
        self::assertSame('sandbox-broker-state', $brokerEnvironment['BROKER_LEDGER_NAMESPACE']);
        $transferEnvironment = array_column(Yaml::parse($files['broker/transfer-patch.yaml'])['spec']['template']['spec']['containers'][0]['env'], 'value', 'name');
        self::assertSame('http://sandbox-broker.sandbox-broker.svc:8080', $transferEnvironment['BROKER_API_URL']);
        self::assertSame(['app.kubernetes.io/name' => 'sandbox-transfer'], $brokerPolicy['spec']['ingress'][1]['from'][0]['podSelector']['matchLabels'], 'the feed');
        self::assertSame('0.0.0.0/0', $brokerPolicy['spec']['egress'][1]['to'][0]['ipBlock']['cidr'], 'the Kubernetes API');
        self::assertSame(['app.kubernetes.io/name' => 'sandbox-broker'], $transferPolicy['spec']['egress'][1]['to'][0]['podSelector']['matchLabels']);
        $stateKustomization = Yaml::parse(preg_replace('/^#.*\n/m', '', $files['broker-state/kustomization.yaml']));
        self::assertSame('sandbox-broker-state', $stateKustomization['namespace']);
        self::assertStringEndsWith('deploy/k8s/broker-state', $stateKustomization['resources'][0]);
        foreach ($files as $name => $content) {
            self::assertStringNotContainsString('sbk_', $content, $name . ' carries no API key');
        }
    }

    public function testModeServiceEmptiesTheDirectCallerRuleAndPinsTheDigest(): void
    {
        $digest = 'sha256:' . str_repeat('ab', 32);
        $files = $this->buildRenderer(['mode' => 'service', 'brokerDigest' => $digest])
            ->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'ghcr.io/ddd-framework/ddd-agent-sandbox-runner', '0.7.0-full');
        self::assertSame([], Yaml::parse($files['network-policy-patch.yaml'])['spec']['ingress']);
        $brokerKustomization = Yaml::parse($files['broker/kustomization.yaml']);
        self::assertSame($digest, $brokerKustomization['images'][0]['digest']);
        self::assertSame('10.53.200.81', Yaml::parse($files['broker/transfer-service-patch.yaml'])['spec']['clusterIP']);
    }

    public function testTheEmptyCallerRuleListOfModeServiceIsAYamlList(): void
    {
        $files = $this->buildRenderer(['mode' => 'service'])
            ->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'ghcr.io/ddd-framework/ddd-agent-sandbox-runner', '0.7.0');
        self::assertStringContainsString('ingress: []', $files['network-policy-patch.yaml'], 'a list, not the mapping { }');
        self::assertStringNotContainsString('ingress: {', $files['network-policy-patch.yaml']);
        self::assertStringContainsString('matchLabels:', $files['broker/broker-network-policy-patch.yaml'], 'selectors stay mappings');
    }

    public function testATransferWithoutAFixedAddressIsRefusedBecauseTheRunnersHaveNoDns(): void
    {
        $this->expectException(BadRequestException::class);
        $this->expectExceptionMessage('transferClusterIP is required');
        $this->buildRenderer(['mode' => 'service', 'transferClusterIP' => null])->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'image', 'tag');
    }

    public function testABrokerImageWithoutDigestIsRefused(): void
    {
        $this->expectException(BadRequestException::class);
        $this->expectExceptionMessage('brokerDigest is required');
        $this->buildRenderer(['mode' => 'both', 'brokerDigest' => null])->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'image', 'tag');
    }

    public function testOneBrokerReplicaIsRenderedAndMoreAreRefused(): void
    {
        $files = $this->buildRenderer(['mode' => 'service'])->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'image', 'tag');
        self::assertSame(1, Yaml::parse($files['broker/broker-patch.yaml'])['spec']['replicas']);
        $this->expectException(BadRequestException::class);
        $this->expectExceptionMessage('exactly one broker replica');
        $this->buildRenderer(['mode' => 'service', 'brokerReplicas' => 2])->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'image', 'tag');
    }

    public function testTheApplyStepsNameTheBrokerOverlayAndTheDriveIngress(): void
    {
        $renderer = $this->buildRenderer(['mode' => 'service']);
        $files = $renderer->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'image', 'tag');
        $applySteps = $renderer->buildApplySteps('deploy/sandbox/dev');
        self::assertStringStartsWith('kubectl apply -k deploy/sandbox/dev/broker-state ', $applySteps[0], 'the ledger state first');
        self::assertStringStartsWith('kubectl apply -k deploy/sandbox/dev/broker ', $applySteps[1], 'then the broker');
        self::assertStringStartsWith('kubectl apply -k deploy/sandbox/dev ', $applySteps[2]);
        self::assertStringContainsString(SandboxDeployRenderService::DRIVE_INGRESS_EXAMPLE_FILE, $applySteps[3]);
        self::assertSame(['kubectl apply -k deploy/sandbox/dev'], $this->buildRenderer(['mode' => 'direct'])->buildApplySteps('deploy/sandbox/dev'));

        $drivePolicy = Yaml::parse($files[SandboxDeployRenderService::DRIVE_INGRESS_EXAMPLE_FILE]);
        self::assertSame('drive-dev', $drivePolicy['metadata']['namespace']);
        self::assertSame(['app' => 'clouddrive-server', 'role' => 'web'], $drivePolicy['spec']['podSelector']['matchLabels']);
        self::assertSame(['app.kubernetes.io/name' => 'sandbox-transfer'], $drivePolicy['spec']['ingress'][0]['from'][0]['podSelector']['matchLabels']);
        self::assertSame('sandbox-broker', $drivePolicy['spec']['ingress'][0]['from'][0]['namespaceSelector']['matchLabels']['kubernetes.io/metadata.name']);
        self::assertSame(8080, $drivePolicy['spec']['ingress'][0]['ports'][0]['port']);
        $kustomization = Yaml::parse($files['kustomization.yaml']);
        self::assertNotContains(SandboxDeployRenderService::DRIVE_INGRESS_EXAMPLE_FILE, $kustomization['resources'], 'never applied by the overlay');
    }

    public function testModeDirectRendersNothingOfTheService(): void
    {
        $files = $this->buildRenderer(['mode' => 'direct'])
            ->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'ghcr.io/ddd-framework/ddd-agent-sandbox-runner', '0.7.0');
        self::assertSame(['kustomization.yaml', 'network-policy-patch.yaml', 'runner-patch.yaml'], array_keys($files));
    }

    public function testAPlaintextKeyInTheTenantFileIsRefused(): void
    {
        file_put_contents($this->projectDirectory . '/deploy/sandbox/dev/tenants.yaml',
            "issuer: x\ntenants: [{id: a, keys: [{key: sbk_abcdefghijkl_" . str_repeat('A', 43) . "}]}]\n");
        $this->expectException(BadRequestException::class);
        $this->expectExceptionMessage('plaintext API key');
        $this->buildRenderer(['mode' => 'both'])->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'image', 'tag');
    }

    public function testAPrivateKeyInThePublicKeyFileIsRefused(): void
    {
        file_put_contents($this->projectDirectory . '/deploy/sandbox/dev/keys/receipt-public-keys.json', '{"keys": [{"kid": "dev-1", "x": "AAAA", "d": "BBBB"}]}');
        $this->expectException(BadRequestException::class);
        $this->expectExceptionMessage('no private part');
        $this->buildRenderer(['mode' => 'both'])->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'image', 'tag');
    }

    public function testAnUnknownModeIsRefused(): void
    {
        $this->expectException(BadRequestException::class);
        $this->buildRenderer(['mode' => 'proxy'])->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'image', 'tag');
    }

    public function testTheUpgradeWindowAddsTheSingleKeyOfTheRunningBrokerToTheRunners(): void
    {
        $files = $this->buildRenderer(['mode' => 'service', 'legacyPublicKeysFile' => 'deploy/sandbox/dev/public-keys.json'])
            ->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'image', 'tag');
        self::assertArrayHasKey('public-keys.json', $files);
        self::assertContains('public-keys.json', Yaml::parse($files['kustomization.yaml'])['configMapGenerator'][0]['files']);
        $environment = array_column(Yaml::parse($files['runner-patch.yaml'])['spec']['template']['spec']['containers'][0]['env'], 'value', 'name');
        self::assertSame('0', $environment['RUNNER_REQUIRE_BOUND_TOKENS']);
        self::assertSame('/etc/sandbox-auth/public-keys.json', $environment['RUNNER_AUTH_PUBLIC_KEYS_FILE']);
        self::assertArrayNotHasKey('broker/public-keys.json', $files, 'the new broker signs per audience only');
    }

    public function testTheSingleKeyFileOf10AloneIsRefusedWithTheWayOut(): void
    {
        $this->expectException(BadRequestException::class);
        $this->expectExceptionMessage('publicKeysDirectory');
        $this->buildRenderer(['mode' => 'service', 'publicKeysDirectory' => null, 'publicKeysFile' => 'deploy/sandbox/dev/public-keys.json'])
            ->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'image', 'tag');
    }

    public function testAMissingAudienceKeyFileIsRefused(): void
    {
        unlink($this->projectDirectory . '/deploy/sandbox/dev/keys/status-public-keys.json');
        $this->expectException(BadRequestException::class);
        $this->expectExceptionMessage('status-public-keys.json');
        $this->buildRenderer(['mode' => 'service'])->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'image', 'tag');
    }

    public function testOwnLedgerNamespaceAndApiAddressesAreRendered(): void
    {
        $files = $this->buildRenderer(['mode' => 'service', 'brokerNamespace' => 'sbx-broker', 'ledgerNamespace' => 'sbx-ledger', 'kubernetesApiCidrs' => ['10.0.0.1/32']])
            ->renderOverlayFiles($this->projectDirectory . '/deploy/sandbox/dev', 'image', 'tag');
        $stateKustomization = Yaml::parse(preg_replace('/^#.*\n/m', '', $files['broker-state/kustomization.yaml']));
        self::assertSame('sbx-ledger', $stateKustomization['namespace']);
        self::assertStringContainsString('sbx-broker', $stateKustomization['patches'][1]['patch'], 'the RoleBinding names the broker namespace');
        self::assertSame('10.0.0.1/32', Yaml::parse($files['broker/broker-network-policy-patch.yaml'])['spec']['egress'][1]['to'][0]['ipBlock']['cidr']);
        $transferEnvironment = array_column(Yaml::parse($files['broker/transfer-patch.yaml'])['spec']['template']['spec']['containers'][0]['env'], 'value', 'name');
        self::assertSame('http://sandbox-broker.sbx-broker.svc:8080', $transferEnvironment['BROKER_API_URL']);
    }
}
