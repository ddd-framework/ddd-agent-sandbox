<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Entities\Conversations\Agent\AgentToolCallProvenance;
use DDD\Domain\AI\Entities\Conversations\AIConversation;
use DDD\Domain\AI\Entities\Conversations\BackgroundJobs\AgentBackgroundJob;
use DDD\Domain\AI\Entities\Conversations\BackgroundJobs\AgentBackgroundJobAdmission;
use DDD\Domain\AI\Entities\Conversations\BackgroundJobs\AgentBackgroundJobStart;
use DDD\Domain\AI\Exceptions\Conversations\AgentBackgroundJobRefusedException;
use DDD\Domain\AI\Exceptions\Conversations\AgentRunClaimLostException;
use DDD\Domain\AI\Services\Conversations\BackgroundJobs\AgentBackgroundJobsService;

/**
 * The background jobs of ddd-agents in memory: admission as the test sets it, jobs as rows of an array, the agent's
 * stop recorded. No database, no run claim.
 */
class FakeAgentBackgroundJobsService extends AgentBackgroundJobsService
{
    /** @var AgentBackgroundJobAdmission|null null = admitted */
    public ?AgentBackgroundJobAdmission $admission = null;

    /** @var string|null the refusal reason of a call that detaches a running call (a sub-agent's foreground command) */
    public ?string $refusalOfDetaching = null;

    /** @var bool whether the next startJob() finds the turn stopped */
    public bool $loseClaimAtStart = false;

    /** @var bool whether the next startJob() is refused */
    public bool $refuseAtStart = false;

    /** @var \Throwable|null what the next startJob() throws before it stores the job (a database error) */
    public ?\Throwable $failureBeforeInsert = null;

    /** @var \Throwable|null what the next startJob() throws after it stored the job (its first check not queued) */
    public ?\Throwable $failureAfterInsert = null;

    /** @var array<int, AgentBackgroundJob> by id */
    public array $jobsById = [];

    /** @var AgentBackgroundJobStart[] every start, in order */
    public array $starts = [];

    /** @var array<int, array{kind: string, detachesRunningCall: bool}> every admission asked */
    public array $admissionCalls = [];

    /** @var int[] the ids of the jobs the agent stopped */
    public array $stoppedJobIds = [];

    public int $detachWindowSeconds = 30;

    public int $nextJobId = 12;

    public function __construct()
    {
    }

    public function decideAdmission(?AgentToolCallProvenance $agentToolCallProvenance, string $kind, bool $detachesRunningCall): AgentBackgroundJobAdmission
    {
        $this->admissionCalls[] = ['kind' => $kind, 'detachesRunningCall' => $detachesRunningCall];
        if ($detachesRunningCall && $this->refusalOfDetaching !== null) {
            return AgentBackgroundJobAdmission::refused($this->refusalOfDetaching, 'Refused: ' . $this->refusalOfDetaching);
        }
        return $this->admission ?? AgentBackgroundJobAdmission::admitted();
    }

    public function startJob(AgentToolCallProvenance $agentToolCallProvenance, AgentBackgroundJobStart $agentBackgroundJobStart): AgentBackgroundJob
    {
        $this->starts[] = $agentBackgroundJobStart;
        if ($this->loseClaimAtStart) {
            throw new AgentRunClaimLostException('the run claim was lost');
        }
        if ($this->refuseAtStart) {
            throw new AgentBackgroundJobRefusedException(AgentBackgroundJobAdmission::refused(AgentBackgroundJobAdmission::REFUSAL_REASON_TOO_MANY_JOBS, 'Too many background jobs run in this conversation.'));
        }
        if ($this->failureBeforeInsert !== null) {
            throw $this->failureBeforeInsert;
        }
        $agentBackgroundJob = new AgentBackgroundJob();
        $agentBackgroundJob->id = $this->nextJobId++;
        $agentBackgroundJob->rootConversationId = 501;
        $agentBackgroundJob->kind = $agentBackgroundJobStart->kind;
        $agentBackgroundJob->reference = $agentBackgroundJobStart->reference;
        $agentBackgroundJob->label = $agentBackgroundJobStart->label;
        $agentBackgroundJob->workspaceKey = $agentBackgroundJobStart->workspaceKey;
        $agentBackgroundJob->deadlineAt = $agentBackgroundJobStart->deadlineAt;
        $agentBackgroundJob->state = AgentBackgroundJob::STATE_RUNNING;
        $this->jobsById[$agentBackgroundJob->id] = $agentBackgroundJob;
        if ($this->failureAfterInsert !== null) {
            throw $this->failureAfterInsert;
        }
        return $agentBackgroundJob;
    }

    public function findUnreportedJobOfReference(string $kind, string $reference): ?AgentBackgroundJob
    {
        foreach (array_reverse($this->jobsById, true) as $agentBackgroundJob) {
            if ($agentBackgroundJob->kind === $kind && $agentBackgroundJob->reference === $reference && !isset($agentBackgroundJob->reportedAt)) {
                return $agentBackgroundJob;
            }
        }
        return null;
    }

    public function stopJobByAgent(AIConversation $rootConversation, int $agentBackgroundJobId): ?AgentBackgroundJob
    {
        $this->stoppedJobIds[] = $agentBackgroundJobId;
        $agentBackgroundJob = $this->jobsById[$agentBackgroundJobId] ?? null;
        if ($agentBackgroundJob !== null) {
            $agentBackgroundJob->state = AgentBackgroundJob::STATE_CANCELLED;
            $agentBackgroundJob->reportedAt = $this->createNow();
        }
        return $agentBackgroundJob;
    }

    public function findJobWithoutCache(int $agentBackgroundJobId): ?AgentBackgroundJob
    {
        return $this->jobsById[$agentBackgroundJobId] ?? null;
    }

    public function getDetachWindowSeconds(): int
    {
        return $this->detachWindowSeconds;
    }
}
