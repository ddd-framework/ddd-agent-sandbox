<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Symfony\Commands;

use DDD\DDDBundle;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerContract;
use DDD\Domain\AI\Services\Sandboxes\SandboxManifestWorkspaceStoreService;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Symfony\Commands\Sandbox\SandboxCheckRunner;
use DDD\Tests\AgentSandbox\Fakes\HealthAnsweringSandboxCheckRunner;
use DDD\Tests\AgentSandbox\Fakes\ProbeAnsweringSandboxRunnerClientService;
use DDD\Tests\AgentSandbox\Fakes\TestableSandboxWorkspacesService;
use PHPUnit\Framework\TestCase;
use ReflectionProperty;
use Symfony\Component\Console\Command\Command;
use Symfony\Component\Console\Tester\CommandTester;

/**
 * `app:agent-sandbox:check-runner --isolation` on a host without a manifest store (workspaces in the drive): the probe
 * session is claimed empty and never touches the workspace store; a probe that cannot run is UNAVAILABLE without exit 1;
 * "does not fit" stays reserved for a contract mismatch of a pod.
 */
class SandboxCheckRunnerIsolationTest extends TestCase
{
    protected TestableSandboxWorkspacesService $sandboxWorkspacesService;

    protected ProbeAnsweringSandboxRunnerClientService $probeRunnerClientService;

    protected function setUp(): void
    {
        $this->sandboxWorkspacesService = new TestableSandboxWorkspacesService();
        $this->probeRunnerClientService = new ProbeAnsweringSandboxRunnerClientService();
        $this->sandboxWorkspacesService->fakeSandboxRunnerClientService = $this->probeRunnerClientService;
        // the store a drive-backed host without a manifest store ends up in: every call throws "not configured"
        $unconfiguredManifestStore = new SandboxManifestWorkspaceStoreService();
        self::assertFalse($unconfiguredManifestStore->isObjectStorageConfigured());
        $this->sandboxWorkspacesService->setWorkspaceStore($unconfiguredManifestStore);
        $this->setContainerInstance(SandboxWorkspacesService::class, $this->sandboxWorkspacesService);
    }

    protected function tearDown(): void
    {
        $this->setContainerInstance(SandboxWorkspacesService::class, null);
    }

    protected function setContainerInstance(string $className, ?object $instance): void
    {
        $container = (new ReflectionProperty(DDDBundle::class, 'defaultContainer'))->getValue();
        $testInstancesProperty = new ReflectionProperty($container, 'testInstances');
        $testInstances = $testInstancesProperty->getValue($container);
        if ($instance === null) {
            unset($testInstances[$className]);
        } else {
            $testInstances[$className] = $instance;
        }
        $testInstancesProperty->setValue($container, $testInstances);
    }

    protected function runCheck(string $podContractVersion = SandboxRunnerContract::CONTRACT_VERSION): CommandTester
    {
        $this->probeRunnerClientService->healthContractVersion = $podContractVersion;
        $commandTester = new CommandTester(new HealthAnsweringSandboxCheckRunner($this->probeRunnerClientService));
        $commandTester->execute(['--isolation' => true]);
        return $commandTester;
    }

    protected function normalizedDisplayOf(CommandTester $commandTester): string
    {
        return (string)preg_replace('/\s+/', ' ', str_replace(['!', '[ERROR]', '[WARNING]', '[OK]'], ' ', $commandTester->getDisplay()));
    }

    public function testADriveHostWithoutManifestStorePassesTheIsolationCheck(): void
    {
        $commandTester = $this->runCheck();
        $display = $this->normalizedDisplayOf($commandTester);
        self::assertSame(Command::SUCCESS, $commandTester->getStatusCode(), $display);
        self::assertStringContainsString('the sessions are isolated as configured', $display);
        self::assertStringNotContainsString('does not fit', $display);
        self::assertStringNotContainsString('sandbox-workspaces', $display);
        self::assertCount(count(SandboxCheckRunner::ISOLATION_PROBES), $this->probeRunnerClientService->executedCommands, 'every probe ran');
        self::assertSame([], $this->probeRunnerClientService->sessionIdsByAddress, 'the probe session was released');
    }

    public function testAProbeThatCannotRunIsUnavailableWithoutExitOne(): void
    {
        $this->probeRunnerClientService->sessionIdsByAddress['10.0.0.1:8080'] = 'held-by-another-workspace';
        $commandTester = $this->runCheck();
        $display = $this->normalizedDisplayOf($commandTester);
        self::assertSame(Command::SUCCESS, $commandTester->getStatusCode(), $display);
        self::assertStringContainsString('isolation: UNAVAILABLE, the probe session could not run: ' . SandboxWorkspacesService::ALL_SLOTS_BUSY_MESSAGE, $display);
        self::assertStringContainsString('the isolation was not probed', $display);
        self::assertStringNotContainsString('does not fit', $display);
    }

    public function testASessionThatReachesTheNetworkFailsWithoutTheContractLine(): void
    {
        $this->probeRunnerClientService->reachedProbeCommands[] = SandboxCheckRunner::ISOLATION_PROBES['public address'];
        $commandTester = $this->runCheck();
        $display = $this->normalizedDisplayOf($commandTester);
        self::assertSame(Command::FAILURE, $commandTester->getStatusCode(), $display);
        self::assertStringContainsString('isolation: a session reached public address', $display);
        self::assertStringContainsString('the network isolation does not hold as configured', $display);
        self::assertStringNotContainsString('does not fit', $display);
    }

    public function testAContractMismatchStillDoesNotFit(): void
    {
        $commandTester = $this->runCheck('0.1.0');
        $display = $this->normalizedDisplayOf($commandTester);
        self::assertSame(Command::FAILURE, $commandTester->getStatusCode(), $display);
        self::assertStringContainsString('contract 0.1.0 does not serve this package', $display);
        self::assertStringContainsString('The sandbox runner does not fit this package or project', $display);
    }
}
