<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Entities\Conversations\Agent\AgentToolCallProvenance;
use DDD\Domain\AI\Entities\Conversations\AIConversation;
use DDD\Domain\AI\Entities\Conversations\BackgroundJobs\AgentBackgroundJob;
use DDD\Domain\AI\Services\Conversations\BackgroundJobs\AgentBackgroundJobsService;
use DDD\Domain\AI\Entities\Sandboxes\SandboxSessionRules;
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
    public FakeAgentBackgroundJobsService $fakeAgentBackgroundJobsService;

    /** @var bool what the rules of the workspace say about background work */
    public bool $allowsBackgroundJobs = true;

    /** @var int[] the pauses asked for before the first read of a direct background job */
    public array $pausedSeconds = [];

    /** @var string the conversation key of the next calls (another conversation that shares the workspace) */
    public string $conversationKey = 'c12';

    public function __construct()
    {
        $this->fakeAgentBackgroundJobsService = new FakeAgentBackgroundJobsService();
    }

    protected function getAgentBackgroundJobsService(): AgentBackgroundJobsService
    {
        return $this->fakeAgentBackgroundJobsService;
    }

    protected function pauseSeconds(int $seconds): void
    {
        $this->pausedSeconds[] = $seconds;
    }

    protected function findRootConversationOfJob(AgentBackgroundJob $agentBackgroundJob): ?AIConversation
    {
        $rootConversation = new AIConversation();
        $rootConversation->id = (int)$agentBackgroundJob->rootConversationId;
        return $rootConversation;
    }

    protected function beginWorkspaceCall(SandboxWorkspacesService $sandboxWorkspacesService, ?AgentToolCallProvenance $agentToolCallProvenance): string
    {
        return 'space-7';
    }

    protected function getSandboxAgentWorkspaceKeysService(): SandboxAgentWorkspaceKeysService
    {
        $conversationKey = $this->conversationKey;
        return new class ($conversationKey) extends SandboxAgentWorkspaceKeysService {
            public function __construct(protected string $fixedConversationKey)
            {
            }

            public function resolveConversationKeyOfCall(?AgentToolCallProvenance $agentToolCallProvenance): string
            {
                return $this->fixedConversationKey;
            }

            public function describeWorkspaceOwner(string $workspaceKey): string
            {
                return 'the space';
            }
        };
    }

    protected function getSandboxSessionRulesService(): SandboxSessionRulesService
    {
        $sandboxSessionRulesService = new class extends SandboxSessionRulesService {
            public bool $allowsBackgroundJobs = true;

            public function __construct()
            {
            }

            public function findRulesOfWorkspace(string $workspaceKey): SandboxSessionRules
            {
                $sandboxSessionRules = parent::findRulesOfWorkspace($workspaceKey);
                $sandboxSessionRules->allowsBackgroundJobs = $this->allowsBackgroundJobs;
                return $sandboxSessionRules;
            }

            public function capCommandTimeoutSeconds(string $workspaceKey, int $requestedTimeoutSeconds, bool $background): int
            {
                return $requestedTimeoutSeconds;
            }
        };
        $sandboxSessionRulesService->allowsBackgroundJobs = $this->allowsBackgroundJobs;
        return $sandboxSessionRulesService;
    }

    protected function recordFileChanges(SandboxWorkspacesService $sandboxWorkspacesService, ?SandboxWorkspaceSyncResult $sandboxWorkspaceSyncResult): void
    {
    }
}
