<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Entities\Conversations\Agent\AgentToolCallProvenance;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use RuntimeException;

/** The shell package whose workspace tools throw right after their session metrics started (a tool that fails) */
class SandboxShellMCPPackageFailingAtWorkspaceStart extends SandboxShellMCPPackageWithoutWorkspaceClaim
{
    public const string FAILURE_MESSAGE = 'the tool failed';

    protected function beginWorkspaceCall(SandboxWorkspacesService $sandboxWorkspacesService, ?AgentToolCallProvenance $agentToolCallProvenance): string
    {
        throw new RuntimeException(static::FAILURE_MESSAGE);
    }
}
