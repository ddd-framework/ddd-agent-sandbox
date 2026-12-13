<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Entities\Conversations\Agent\AgentToolCallProvenance;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;

/** The shell package with the start of a call's session metrics callable from a test (a call that never finishes) */
class SandboxShellMCPPackageWithOpenSessionMetrics extends SandboxShellMCPPackageWithoutWorkspaceClaim
{
    public function openSessionMetricsOfCall(SandboxWorkspacesService $sandboxWorkspacesService, AgentToolCallProvenance $agentToolCallProvenance): void
    {
        $this->beginSessionMetricsOfCall($sandboxWorkspacesService, $agentToolCallProvenance);
    }
}
