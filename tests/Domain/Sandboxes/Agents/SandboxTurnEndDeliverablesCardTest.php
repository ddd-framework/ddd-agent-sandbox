<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Agents;

use DDD\Domain\AI\Entities\Conversations\AIConversation;
use DDD\Domain\AI\Entities\Sandboxes\SandboxTurnEndCommit;
use DDD\Tests\AgentSandbox\Fakes\RecordingAgentTurnDeliverablesService;
use DDD\Tests\AgentSandbox\Fakes\SandboxSettledTurnFlushListenerWithDeliverablesService;
use PHPUnit\Framework\TestCase;
use stdClass;

/**
 * The results the turn-end commit made visible go to ddd-agents' deliverables service (2.9+), which shows the files
 * no card of the turn showed; a ddd-agents without that service gets nothing and the turn never fails.
 */
class SandboxTurnEndDeliverablesCardTest extends TestCase
{
    public function testTheCommittedResultsAreHandedToTheDeliverablesService(): void
    {
        $recordingAgentTurnDeliverablesService = new RecordingAgentTurnDeliverablesService();
        $listener = new SandboxSettledTurnFlushListenerWithDeliverablesService();
        $listener->agentTurnDeliverablesService = $recordingAgentTurnDeliverablesService;

        $listener->showResultFilesCommittedAtTurnEnd($this->buildConversation(41), $this->buildCommit(['drive/24', 'drive/28']));

        self::assertSame([41], $recordingAgentTurnDeliverablesService->conversationIds);
        self::assertSame(['clouddrive'], $recordingAgentTurnDeliverablesService->storeNames);
        self::assertSame(['drive/24,drive/28'], $recordingAgentTurnDeliverablesService->joinedFileReferences);
    }

    public function testACommitWithoutResultsCallsNothing(): void
    {
        $recordingAgentTurnDeliverablesService = new RecordingAgentTurnDeliverablesService();
        $listener = new SandboxSettledTurnFlushListenerWithDeliverablesService();
        $listener->agentTurnDeliverablesService = $recordingAgentTurnDeliverablesService;

        $listener->showResultFilesCommittedAtTurnEnd($this->buildConversation(41), SandboxTurnEndCommit::ofSummaryLine('committed 1 file'));

        self::assertSame([], $recordingAgentTurnDeliverablesService->conversationIds);
    }

    public function testAnOlderDddAgentsWithoutTheServiceOrItsMethodIsLeftAlone(): void
    {
        $listener = new SandboxSettledTurnFlushListenerWithDeliverablesService();
        $listener->showResultFilesCommittedAtTurnEnd($this->buildConversation(41), $this->buildCommit(['drive/24']));

        $listener->agentTurnDeliverablesService = new stdClass();
        $listener->showResultFilesCommittedAtTurnEnd($this->buildConversation(41), $this->buildCommit(['drive/24']));

        $this->addToAssertionCount(1);
    }

    /**
     * @param string[] $resultFileReferences
     */
    protected function buildCommit(array $resultFileReferences): SandboxTurnEndCommit
    {
        $sandboxTurnEndCommit = SandboxTurnEndCommit::ofSummaryLine('committed');
        $sandboxTurnEndCommit->fileStoreName = 'clouddrive';
        $sandboxTurnEndCommit->resultFileReferences = $resultFileReferences;
        return $sandboxTurnEndCommit;
    }

    protected function buildConversation(int $conversationId): AIConversation
    {
        $conversation = new AIConversation();
        $conversation->id = $conversationId;
        return $conversation;
    }
}
