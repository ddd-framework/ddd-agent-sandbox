<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Entities\Conversations\Agent\AgentToolCallProvenance;
use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceSyncResult;
use DDD\Domain\AI\Services\Sandboxes\Agents\SandboxAgentWorkspaceKeysService;
use DDD\Domain\AI\Services\Sandboxes\SandboxSessionRulesService;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Presentation\Mcp\Client\Sandbox\SandboxShellMCPPackage;

/**
 * The shell package with its surroundings answered in place: a fixed workspace, no session rules, no record of file
 * changes. The formatting of the answers is the package's own, untouched.
 */
class SandboxShellMCPPackageWithoutWorkspaceClaim extends SandboxShellMCPPackage
{
    protected function beginWorkspaceCall(SandboxWorkspacesService $sandboxWorkspacesService, ?AgentToolCallProvenance $agentToolCallProvenance): string
    {
        return 'space-7';
    }

    protected function getSandboxAgentWorkspaceKeysService(): SandboxAgentWorkspaceKeysService
    {
        return new class extends SandboxAgentWorkspaceKeysService {
            public function __construct()
            {
            }

            public function resolveConversationKeyOfCall(?AgentToolCallProvenance $agentToolCallProvenance): string
            {
                return 'c12';
            }

            public function describeWorkspaceOwner(string $workspaceKey): string
            {
                return 'the space';
            }
        };
    }

    protected function getSandboxSessionRulesService(): SandboxSessionRulesService
    {
        return new class extends SandboxSessionRulesService {
            public function __construct()
            {
            }

            public function capCommandTimeoutSeconds(string $workspaceKey, int $requestedTimeoutSeconds, bool $background): int
            {
                return $requestedTimeoutSeconds;
            }
        };
    }

    protected function recordFileChanges(SandboxWorkspacesService $sandboxWorkspacesService, ?SandboxWorkspaceSyncResult $sandboxWorkspaceSyncResult): void
    {
    }
}
