<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes\Service;

use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHandle;
use DDD\Domain\AI\Services\Sandboxes\SandboxRunnerClientService;

/** The real client with a chosen transport for new sessions (no configuration read) and the sandbox enabled */
class ServiceSandboxRunnerClientService extends SandboxRunnerClientService
{
    public string $transportNameForTest = SandboxRunnerHandle::TRANSPORT_SERVICE;

    public function getTransportName(): string
    {
        return $this->transportNameForTest;
    }

    public function isSandboxEnabled(): bool
    {
        return true;
    }
}
