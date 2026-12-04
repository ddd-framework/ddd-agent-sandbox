<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes\Service;

use DDD\Domain\AI\Services\Sandboxes\SandboxRunnerClientService;
use DDD\Tests\AgentSandbox\Fakes\TestableSandboxWorkspacesService;

/** The workspace service over the real client and the service transport, against the sandbox service in memory */
class ServiceTransportSandboxWorkspacesService extends TestableSandboxWorkspacesService
{
    public FakeSandboxServiceHandler $fakeSandboxServiceHandler;

    public TestableSandboxServiceRunnerTransportService $testableSandboxServiceRunnerTransportService;

    public ServiceSandboxRunnerClientService $serviceSandboxRunnerClientService;

    public function __construct()
    {
        parent::__construct();
        $this->fakeSandboxServiceHandler = new FakeSandboxServiceHandler();
        $this->testableSandboxServiceRunnerTransportService = new TestableSandboxServiceRunnerTransportService($this->fakeSandboxServiceHandler);
        $this->serviceSandboxRunnerClientService = new ServiceSandboxRunnerClientService();
        $this->serviceSandboxRunnerClientService->useTransport($this->testableSandboxServiceRunnerTransportService);
    }

    /**
     * A second process of the application beside `$other`: the same sandbox service and workspace store, a cache of its
     * own (it never saw the session `$other` holds, as when both claim at once or the session entry got lost).
     */
    public static function besideOf(self $other): static
    {
        $sandboxWorkspacesService = new static();
        $sandboxWorkspacesService->fakeSandboxServiceHandler = $other->fakeSandboxServiceHandler;
        $sandboxWorkspacesService->testableSandboxServiceRunnerTransportService = new TestableSandboxServiceRunnerTransportService($other->fakeSandboxServiceHandler);
        $sandboxWorkspacesService->serviceSandboxRunnerClientService->useTransport($sandboxWorkspacesService->testableSandboxServiceRunnerTransportService);
        $sandboxWorkspacesService->inMemorySandboxWorkspaceStore = $other->inMemorySandboxWorkspaceStore;
        $sandboxWorkspacesService->setWorkspaceStore($other->inMemorySandboxWorkspaceStore);
        return $sandboxWorkspacesService;
    }

    protected function getSandboxRunnerClientService(): SandboxRunnerClientService
    {
        return $this->serviceSandboxRunnerClientService;
    }
}
