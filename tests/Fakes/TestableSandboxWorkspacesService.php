<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Services\Sandboxes\SandboxCallChangesService;
use DDD\Domain\AI\Services\Sandboxes\SandboxRunnerClientService;
use DDD\Domain\AI\Services\Sandboxes\SandboxSessionRulesService;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Infrastructure\Cache\Cache;
use Psr\Log\LoggerInterface;
use Psr\Log\NullLogger;

/** The workspace service on a fake runner, an in-memory store and cache; flush processes are counted, not started */
class TestableSandboxWorkspacesService extends SandboxWorkspacesService
{
    public FakeSandboxRunnerClientService $fakeSandboxRunnerClientService;

    public InMemorySandboxCache $inMemorySandboxCache;

    public InMemorySandboxWorkspaceStore $inMemorySandboxWorkspaceStore;

    /** @var string[] workspace keys of the flush processes started */
    public array $startedFlushProcesses = [];

    /** @var SandboxCallChangesService|null the limits of a test; null = the defaults */
    public ?SandboxCallChangesService $sandboxCallChangesService = null;

    public function __construct()
    {
        $this->fakeSandboxRunnerClientService = new FakeSandboxRunnerClientService();
        $this->inMemorySandboxCache = new InMemorySandboxCache();
        $this->inMemorySandboxWorkspaceStore = new InMemorySandboxWorkspaceStore();
        $this->setWorkspaceStore($this->inMemorySandboxWorkspaceStore);
    }

    protected function getCache(): Cache
    {
        return $this->inMemorySandboxCache;
    }

    protected function getSandboxCallChangesService(): SandboxCallChangesService
    {
        return $this->sandboxCallChangesService ?? new SandboxCallChangesService();
    }

    protected function getSandboxRunnerClientService(): SandboxRunnerClientService
    {
        return $this->fakeSandboxRunnerClientService;
    }

    protected function getSandboxSessionRulesService(): SandboxSessionRulesService
    {
        return new SandboxSessionRulesService();
    }

    protected function startFlushProcess(string $workspaceKey): void
    {
        $this->startedFlushProcesses[] = $workspaceKey;
    }

    protected function pauseBeforeRetry(): void
    {
    }

    /** @var int the pauses taken while the files shell was busy */
    public int $filesShellBusyPauses = 0;

    protected function pauseWhileFilesShellBusy(): void
    {
        $this->filesShellBusyPauses++;
    }

    public function getTimingLogger(): LoggerInterface
    {
        return new NullLogger();
    }
}
