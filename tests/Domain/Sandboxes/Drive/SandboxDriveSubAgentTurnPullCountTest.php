<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Drive;

use DDD\Domain\AI\Entities\Sandboxes\Drive\SandboxDriveSessionState;
use DDD\Domain\AI\Entities\Sandboxes\SandboxCallContext;
use DDD\Tests\AgentSandbox\Fakes\Drive\FakeDriveCallLog;
use DDD\Tests\AgentSandbox\Fakes\Drive\FakeDriveWorkingCopiesService;
use DDD\Tests\AgentSandbox\Fakes\Drive\TestableSandboxDriveWorkspaceStoreService;
use PHPUnit\Framework\TestCase;

/**
 * The drive calls of the shell calls of one delegation tree: the parent and its sub-agents share the root's
 * conversation key, each with a turn key of its own, and their calls take turns at the workspace (an inline turn runs
 * its sub-agents in the same process). Each turn pulls once; a switch back to a turn that pulled pulls nothing.
 */
class SandboxDriveSubAgentTurnPullCountTest extends TestCase
{
    protected const string FIND_WORKING_COPY = FakeDriveWorkingCopiesService::class . '::find';

    protected const string FIND_CHANGES = FakeDriveWorkingCopiesService::class . '::findChangesSince';

    protected const string CONSUME_PULL_MARK = FakeDriveWorkingCopiesService::class . '::consumePullRequest';

    public function testParentAndSubAgentCallsTakingTurnsPullOncePerTurn(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('owner-turn'));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');

        $callCountsByTurn = [];
        foreach (['owner-turn', 'sub-agent-1', 'owner-turn', 'sub-agent-2', 'sub-agent-1', 'owner-turn', 'sub-agent-2'] as $callNumber => $turnKey) {
            FakeDriveCallLog::reset();
            $sandboxWorkspacesService->setCallContext($this->buildCallContext($turnKey));
            $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
            $callCountsByTurn[$callNumber . ' ' . $turnKey] = FakeDriveCallLog::countByMethod();
        }

        $pullCount = 0;
        foreach ($callCountsByTurn as $callName => $callCounts) {
            // every call consumes the pull mark, by the working copy's id (no read of the working copy before it)
            self::assertSame(1, $callCounts[static::CONSUME_PULL_MARK] ?? 0, $callName);
            if (($callCounts[static::FIND_CHANGES] ?? 0) > 0) {
                $pullCount++;
                continue;
            }
            self::assertArrayNotHasKey(static::FIND_WORKING_COPY, $callCounts, $callName . ': ' . json_encode($callCounts));
        }
        // the two sub-agents pull once each at their first call; the owner's turn pulled at the claim's turn already
        self::assertSame(2, $pullCount, json_encode($callCountsByTurn));
        self::assertSame(2, $callCountsByTurn['1 sub-agent-1'][static::FIND_CHANGES] ?? 0, 'the own drive and the library mount');
        self::assertArrayNotHasKey(static::FIND_CHANGES, $callCountsByTurn['2 owner-turn'], 'back to the owner turn: no second pull');
    }

    public function testANewOwnerTurnPullsAgain(): void
    {
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();
        $sandboxWorkspacesService = $driveStore->testableSandboxWorkspacesService;
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('owner-turn-1'));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('sub-agent-1'));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');

        FakeDriveCallLog::reset();
        $sandboxWorkspacesService->setCallContext($this->buildCallContext('owner-turn-2'));
        $sandboxWorkspacesService->readWorkspaceFileBytes('space-3', 'a.txt');

        self::assertGreaterThan(0, FakeDriveCallLog::countByMethod()[static::FIND_CHANGES] ?? 0, 'a turn never seen pulls');
    }

    public function testAStateOfAnOlderProcessKeepsItsLastPulledTurn(): void
    {
        $sandboxDriveSessionState = SandboxDriveSessionState::fromCachedValue(['sessionId' => 's1', 'driveWorkingCopyId' => 4, 'pulledTurnsByConversation' => ['conversation-5' => 'owner-turn']]);

        self::assertTrue($sandboxDriveSessionState->hasPulledTurn('conversation-5', 'owner-turn'));
        self::assertFalse($sandboxDriveSessionState->hasPulledTurn('conversation-5', 'sub-agent-1'));
        self::assertFalse($sandboxDriveSessionState->hasPulledTurn('conversation-6', 'owner-turn'));
    }

    public function testTheStateRemembersABoundedNumberOfTurns(): void
    {
        $sandboxDriveSessionState = new SandboxDriveSessionState();
        for ($turnNumber = 1; $turnNumber <= SandboxDriveSessionState::MAX_PULLED_TURN_MARKS + 5; $turnNumber++) {
            $sandboxDriveSessionState->notePulledTurn('conversation-5', 'turn-' . $turnNumber);
        }
        $sandboxDriveSessionState->notePulledTurn('conversation-5', 'turn-' . (SandboxDriveSessionState::MAX_PULLED_TURN_MARKS + 5));

        self::assertCount(SandboxDriveSessionState::MAX_PULLED_TURN_MARKS, $sandboxDriveSessionState->pulledTurnMarks);
        self::assertFalse($sandboxDriveSessionState->hasPulledTurn('conversation-5', 'turn-1'), 'the oldest went');
        self::assertTrue($sandboxDriveSessionState->hasPulledTurn('conversation-5', 'turn-6'));
        $restoredState = SandboxDriveSessionState::fromCachedValue($sandboxDriveSessionState->toCachedValue());
        self::assertSame($sandboxDriveSessionState->pulledTurnMarks, $restoredState->pulledTurnMarks);
    }

    protected function buildCallContext(string $turnKey): SandboxCallContext
    {
        $sandboxCallContext = new SandboxCallContext();
        $sandboxCallContext->workspaceKey = 'space-3';
        $sandboxCallContext->conversationKey = 'conversation-5';
        $sandboxCallContext->turnKey = $turnKey;
        $sandboxCallContext->agentSpaceId = 3;
        return $sandboxCallContext;
    }
}
