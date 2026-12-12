<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes\Agents;

use DDD\Domain\AI\Entities\Conversations\AIConversation;
use DDD\Domain\AI\Entities\Sandboxes\SandboxTurnEndCommit;
use DDD\Domain\AI\Listeners\Conversations\AIConversationSettledOwnerTurnListener;
use DDD\Domain\AI\Services\Conversations\Agent\AgentTurnDeliverablesService;
use DDD\Domain\AI\Services\Sandboxes\SandboxRunnerClientService;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Infrastructure\Exceptions\ConflictException;
use DDD\Infrastructure\Exceptions\InternalErrorException;
use DDD\Infrastructure\Services\DDDService;
use Throwable;

/**
 * Saves the workspace of a conversation once its owner turn is settled (ddd-agents calls it in the worker, after the
 * release): a change the turn's tools left to the write-behind is in the store before the owner reads the answer,
 * instead of whenever its flush process gets to it. Idempotent; without an open unsaved mark it costs one cache read.
 * A workspace a live store serves (the drive store) is committed instead: what the conversation changed becomes
 * visible in the drive, a conflict comes back as a note of the next call, and the files of `out/` it committed are
 * handed to ddd-agents (2.9+), which shows those no card of the turn showed.
 */
class SandboxSettledTurnFlushListener implements AIConversationSettledOwnerTurnListener
{
    /** @var string The method of ddd-agents' `AgentTurnDeliverablesService` (2.9) that shows files committed at the turn's end */
    public const string SHOW_FILES_COMMITTED_AT_TURN_END_METHOD = 'showFilesCommittedAtTurnEnd';

    /**
     * @param AIConversation $conversation
     * @return void
     * @throws ConflictException
     * @throws InternalErrorException
     */
    public function afterSettledOwnerTurn(AIConversation $conversation): void
    {
        /** @var SandboxRunnerClientService $sandboxRunnerClientService */
        $sandboxRunnerClientService = DDDService::instance()->getService(SandboxRunnerClientService::class);
        if (!$sandboxRunnerClientService->isSandboxEnabled()) {
            return;
        }
        /** @var SandboxAgentWorkspaceKeysService $sandboxAgentWorkspaceKeysService */
        $sandboxAgentWorkspaceKeysService = DDDService::instance()->getService(SandboxAgentWorkspaceKeysService::class);
        $workspaceKey = $sandboxAgentWorkspaceKeysService->resolveWorkspaceKeyOfConversation($conversation);
        if ($workspaceKey === null) {
            return;
        }
        /** @var SandboxWorkspacesService $sandboxWorkspacesService */
        $sandboxWorkspacesService = DDDService::instance()->getService(SandboxWorkspacesService::class);
        if ($sandboxWorkspacesService->findLiveStoreOfWorkspace($workspaceKey) !== null) {
            // a drive workspace: the turn end commits what this conversation changed (never fails the turn)
            $rootConversationId = isset($conversation->id) ? (int)$conversation->getTreeRootConversationId() : 0;
            if ($rootConversationId > 0) {
                $sandboxTurnEndCommit = $sandboxWorkspacesService->commitAtTurnEndReportingResultFiles(
                    $workspaceKey,
                    SandboxAgentWorkspaceKeysService::buildConversationKey($rootConversationId),
                    (int)($conversation->accountId ?? 0)
                );
                $this->showResultFilesCommittedAtTurnEnd($conversation, $sandboxTurnEndCommit);
            }
            return;
        }
        if ($sandboxWorkspacesService->findDirtyMark($workspaceKey) === null) {
            return;
        }
        $sandboxWorkspacesService->flushPendingChanges($workspaceKey);
    }

    /**
     * Hands the results the turn-end commit made visible (the files of `out/`) to ddd-agents' deliverables service:
     * every file no `DriveFiles` card of the turn showed gets one card from the platform, after a normal end and a
     * budget close alike. Nothing with a ddd-agents without that service (before 2.9); never fails the turn.
     */
    public function showResultFilesCommittedAtTurnEnd(AIConversation $conversation, SandboxTurnEndCommit $sandboxTurnEndCommit): void
    {
        if (!$sandboxTurnEndCommit->hasResultFiles()) {
            return;
        }
        try {
            $agentTurnDeliverablesService = $this->findAgentTurnDeliverablesService();
            if ($agentTurnDeliverablesService === null || !method_exists($agentTurnDeliverablesService, static::SHOW_FILES_COMMITTED_AT_TURN_END_METHOD)) {
                return;
            }
            $agentTurnDeliverablesService->{static::SHOW_FILES_COMMITTED_AT_TURN_END_METHOD}(
                $conversation,
                $sandboxTurnEndCommit->fileStoreName,
                $sandboxTurnEndCommit->resultFileReferences
            );
        } catch (Throwable $throwable) {
            // best effort: the files are committed, the card is a convenience
            /** @var SandboxWorkspacesService $sandboxWorkspacesService */
            $sandboxWorkspacesService = DDDService::instance()->getService(SandboxWorkspacesService::class);
            $sandboxWorkspacesService->getTimingLogger()->error(sprintf('sandboxWorkspace.turnEnd conversation=%s: the card of the committed results failed: %s', (string)($conversation->id ?? '?'), mb_substr($throwable->getMessage(), 0, 300)));
        }
    }

    /**
     * ddd-agents' `AgentTurnDeliverablesService` (from 2.9); null when the installed ddd-agents has none. An object,
     * not the class, so this package loads against older ddd-agents versions.
     */
    protected function findAgentTurnDeliverablesService(): ?object
    {
        if (!class_exists(AgentTurnDeliverablesService::class)) {
            return null;
        }
        return DDDService::instance()->getService(AgentTurnDeliverablesService::class);
    }
}
