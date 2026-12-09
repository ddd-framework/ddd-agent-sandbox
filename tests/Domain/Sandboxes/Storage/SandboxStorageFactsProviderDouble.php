<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Storage;

use DDD\Domain\AI\Entities\Conversations\Agent\AgentToolCallProvenance;
use DDD\Domain\AI\Services\Sandboxes\Agents\Storage\SandboxStorageFactsProviderService;

/** The provider with the sandbox switch and the store kind set by the test (no runner, no store) */
class SandboxStorageFactsProviderDouble extends SandboxStorageFactsProviderService
{
    protected bool $isSandboxEnabledHere = true;

    protected bool $isDriveWorkspaceHere = true;

    public static function create(bool $isSandboxEnabledHere, bool $isDriveWorkspaceHere): static
    {
        $sandboxStorageFactsProviderDouble = new static();
        $sandboxStorageFactsProviderDouble->isSandboxEnabledHere = $isSandboxEnabledHere;
        $sandboxStorageFactsProviderDouble->isDriveWorkspaceHere = $isDriveWorkspaceHere;
        return $sandboxStorageFactsProviderDouble;
    }

    protected function isSandboxEnabled(): bool
    {
        return $this->isSandboxEnabledHere;
    }

    protected function isDriveWorkspaceOfCall(?AgentToolCallProvenance $callProvenance): bool
    {
        return $this->isDriveWorkspaceHere;
    }
}
