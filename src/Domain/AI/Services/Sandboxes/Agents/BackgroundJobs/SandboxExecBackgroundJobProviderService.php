<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes\Agents\BackgroundJobs;

use DDD\Domain\AI\Entities\Conversations\BackgroundJobs\AgentBackgroundJob;
use DDD\Domain\AI\Entities\Conversations\BackgroundJobs\AgentBackgroundJobOutcome;
use DDD\Domain\AI\Entities\Conversations\BackgroundJobs\AgentBackgroundJobReading;
use DDD\Domain\AI\Entities\MCPPackages\ToolResultUntrustedSegments;
use DDD\Domain\AI\Entities\Sandboxes\SandboxCallContext;
use DDD\Domain\AI\Entities\Sandboxes\SandboxDetachedExec;
use DDD\Domain\AI\Entities\Sandboxes\SandboxDetachedExecReference;
use DDD\Domain\AI\Entities\Sandboxes\SandboxExecView;
use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceSyncResult;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;
use DDD\Domain\AI\Services\Conversations\BackgroundJobs\AgentBackgroundJobProviderInterface;
use DDD\Domain\AI\Services\Sandboxes\Agents\SandboxAgentWorkspaceKeysService;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Infrastructure\Exceptions\ConflictException;
use DDD\Infrastructure\Exceptions\InternalErrorException;
use DDD\Infrastructure\Services\DDDService;
use DDD\Infrastructure\Services\Service;
use Throwable;

/**
 * The background jobs of kind `sandbox.exec`: a command of the `shell` tool that still ran after its window and was
 * detached ({@see \DDD\Presentation\Mcp\Client\Sandbox\SandboxShellMCPPackage::shell()}), or over the direct transport a
 * background job the tool registered. Reference `<sandboxId>:<execId>` ({@see SandboxDetachedExec::buildReference()}),
 * the job's `workspaceKey` names the workspace.
 *
 * Every read goes through the session the cache holds for the workspace ({@see SandboxWorkspacesService::readDetachedExec()}):
 * no claim, no restore. A missing session, another session or an ended sandbox (410) ends the job LOST. A `drive`
 * verb the command calls after it was detached is refused (the command goes on; the job waits for the host once);
 * the files stay in the working copy until a `drive commit` of its own. After the end the outcome is read and the
 * workspace is saved right away, under the workspace's save lock.
 */
class SandboxExecBackgroundJobProviderService extends Service implements AgentBackgroundJobProviderInterface
{
    public const string KIND = 'sandbox.exec';

    /** @var string The answer to a `drive` verb of a command that runs in the background */
    public const string DRIVE_VERB_REFUSAL_TEXT = 'Not available in a command that runs in the background: run `drive commit` as its own command.';

    /** @var string The note of the reading after a refused `drive` verb (kept as the job's live note) */
    public const string DRIVE_VERB_REFUSED_NOTE = 'a drive verb was refused';

    /** @var string The note of a job whose session is gone */
    public const string SESSION_GONE_NOTE = 'the sandbox session is gone';

    /** @var string The outcome of a job whose session ended before its result was read */
    public const string SESSION_ENDED_TEXT = 'The sandbox session ended before the result was read. Files it wrote after the last save are lost.';

    /** @var string The outcome line after a refused `drive` verb */
    public const string DRIVE_VERB_REFUSED_LINE = 'A `drive` verb inside the command was refused: run `drive commit` as its own command now; until then the files are in the working copy.';

    /** @var string The outcome line after the save */
    public const string FILES_SAVED_LINE = 'Files of the workspace are saved.';

    /** @var string The outcome line of a failed save (%s: the reason) */
    public const string SAVE_FAILED_LINE = 'Saving the files failed (%s): they are in the working copy; run `drive commit`.';

    /** @var string The source named on the marked passage of the command's output */
    public const string OUTPUT_SOURCE = 'output of the background command';

    /** @var string The source named on the marked line of the files the command changed (their names come from the command) */
    public const string CHANGED_FILES_SOURCE = 'files the background command changed';

    /** @var string The source named on the marked reason of a failed save (it can name the command's files) */
    public const string SAVE_FAILURE_SOURCE = 'reason the save failed';

    public function getKind(): string
    {
        return static::KIND;
    }

    public function isObservedByReading(): bool
    {
        return true;
    }

    /**
     * @throws SandboxRunnerException the service did not answer (the core reads again later)
     * @throws ConflictException
     */
    public function readState(AgentBackgroundJob $agentBackgroundJob): AgentBackgroundJobReading
    {
        $execReference = static::parseJobReference($agentBackgroundJob);
        if ($execReference === null) {
            return AgentBackgroundJobReading::ended(AgentBackgroundJob::STATE_LOST, static::SESSION_GONE_NOTE);
        }
        $workspaceKey = (string)$execReference->workspaceKey;
        $sandboxId = $execReference->sandboxId;
        $execId = $execReference->execId;
        $sandboxWorkspacesService = $this->getSandboxWorkspacesService();
        $sandboxExecView = $sandboxWorkspacesService->readDetachedExec($workspaceKey, $sandboxId, $execId);
        if ($sandboxExecView === null) {
            return AgentBackgroundJobReading::ended(AgentBackgroundJob::STATE_LOST, static::SESSION_GONE_NOTE);
        }
        if ($sandboxExecView->isFinished()) {
            return AgentBackgroundJobReading::ended(static::mapEndState($sandboxExecView), static::buildEndNote($sandboxExecView));
        }
        if ($sandboxExecView->isPaused() && !$sandboxExecView->driveRequests->isEmpty()) {
            $sandboxWorkspacesService->refuseDriveRequestsOfDetachedExec($workspaceKey, $sandboxId, $execId, $sandboxExecView->driveRequests, static::DRIVE_VERB_REFUSAL_TEXT);
            return AgentBackgroundJobReading::waitingForHost(static::DRIVE_VERB_REFUSED_NOTE);
        }
        // the note of a refused drive verb stays with the job: its outcome names it
        return AgentBackgroundJobReading::running(static::hasRefusedDriveVerb($agentBackgroundJob) ? static::DRIVE_VERB_REFUSED_NOTE : null);
    }

    /**
     * Reads the result (exit, duration, start and end of the output, the spill file) and saves the workspace in this
     * process, as the job's owner and in the conversation of the job's root. Repeatable: a second save finds nothing new.
     *
     * @throws SandboxRunnerException the service did not answer
     * @throws InternalErrorException
     */
    public function collectOutcome(AgentBackgroundJob $agentBackgroundJob): AgentBackgroundJobOutcome
    {
        $execReference = static::parseJobReference($agentBackgroundJob);
        if ($execReference === null) {
            return AgentBackgroundJobOutcome::create(static::SESSION_ENDED_TEXT);
        }
        $workspaceKey = (string)$execReference->workspaceKey;
        $sandboxId = $execReference->sandboxId;
        $execId = $execReference->execId;
        $sandboxWorkspacesService = $this->getSandboxWorkspacesService();
        $sandboxExecView = $sandboxWorkspacesService->readDetachedExec($workspaceKey, $sandboxId, $execId);
        if ($sandboxExecView === null) {
            return AgentBackgroundJobOutcome::create(static::SESSION_ENDED_TEXT);
        }
        $closingLines = [];
        if (static::hasRefusedDriveVerb($agentBackgroundJob)) {
            $closingLines[] = static::DRIVE_VERB_REFUSED_LINE;
        }
        array_push($closingLines, ...$this->saveWorkspaceOfJob($agentBackgroundJob, $workspaceKey, $sandboxId, $execId));
        $result = $sandboxExecView->result ?? [];
        $spillPath = static::toRelativePath((string)($result['spillPath'] ?? ''));
        $durationMilliseconds = $result['durationMs'] ?? null;
        return AgentBackgroundJobOutcome::create(
            static::buildOutcomeText($sandboxExecView, $closingLines),
            $spillPath !== '' ? $spillPath : null,
            $sandboxExecView->findExitCode(),
            is_numeric($durationMilliseconds) ? round(((int)$durationMilliseconds) / 1000, 1) : null
        );
    }

    /**
     * @throws SandboxRunnerException
     * @throws ConflictException
     */
    public function cancel(AgentBackgroundJob $agentBackgroundJob): void
    {
        $execReference = static::parseJobReference($agentBackgroundJob);
        if ($execReference === null) {
            return;
        }
        $this->getSandboxWorkspacesService()->killDetachedExec((string)$execReference->workspaceKey, $execReference->sandboxId, $execReference->execId);
    }

    /**
     * `shell default · running 95 s`, from the mark beside the session (no call to the sandbox).
     */
    public function describeLive(AgentBackgroundJob $agentBackgroundJob): ?string
    {
        $execReference = static::parseJobReference($agentBackgroundJob);
        if ($execReference === null) {
            return null;
        }
        $sandboxDetachedExec = $this->getSandboxWorkspacesService()->findDetachedExecs((string)$execReference->workspaceKey)->findByExecId($execReference->execId);
        $startedAt = $sandboxDetachedExec?->startedAt ?? ($agentBackgroundJob->startedAt ?? null)?->getTimestamp();
        $runningPart = $startedAt !== null ? 'running ' . max(0, time() - $startedAt) . ' s' : 'running';
        return $sandboxDetachedExec !== null && $sandboxDetachedExec->shellName !== '' ? 'shell ' . $sandboxDetachedExec->shellName . ' · ' . $runningPart : $runningPart;
    }

    /**
     * Saves what the command changed: the call context names the workspace, the root's conversation, the space and the
     * job's owner (the live store saves as that operator); no file-change record (no tool call carries this save).
     *
     * @param AgentBackgroundJob $agentBackgroundJob
     * @param string $workspaceKey
     * @param string $sandboxId
     * @param string $execId
     * @return string[] the closing lines of the outcome: the changed files and whether they are saved
     */
    protected function saveWorkspaceOfJob(AgentBackgroundJob $agentBackgroundJob, string $workspaceKey, string $sandboxId, string $execId): array
    {
        $sandboxWorkspacesService = $this->getSandboxWorkspacesService();
        $rootConversationId = (int)($agentBackgroundJob->rootConversationId ?? 0);
        $conversationKey = $rootConversationId > 0 ? SandboxAgentWorkspaceKeysService::buildConversationKey($rootConversationId) : SandboxWorkspacesService::CONVERSATION_KEY_WITHOUT_CONVERSATION;
        $sandboxCallContext = new SandboxCallContext();
        $sandboxCallContext->workspaceKey = $workspaceKey;
        $sandboxCallContext->conversationKey = $conversationKey;
        $sandboxCallContext->agentSpaceId = $agentBackgroundJob->agentSpaceId ?? null;
        $sandboxCallContext->operatorAccountId = $agentBackgroundJob->accountId ?? null;
        $sandboxCallContext->recordsFileChanges = false;
        try {
            $sandboxWorkspacesService->setCallContext($sandboxCallContext);
            $sandboxWorkspaceSyncResult = $sandboxWorkspacesService->saveAfterDetachedExec($workspaceKey, $sandboxId, $execId, $conversationKey);
        } catch (Throwable $throwable) {
            // the result is reported all the same; the reason of the failed save goes into it and into the log
            DDDService::instance()->getLogger()->error(sprintf('sandboxWorkspace.backgroundJob.save workspace=%s exec=%s failed: %s', $workspaceKey, $execId, $throwable->getMessage()), ['exception' => $throwable]);
            return [static::buildSaveFailedLine($throwable->getMessage())];
        } finally {
            $sandboxWorkspacesService->setCallContext(null);
        }
        if ($sandboxWorkspaceSyncResult === null) {
            return [static::SESSION_ENDED_TEXT];
        }
        $closingLines = [];
        $syncLine = $sandboxWorkspaceSyncResult->toLlmLine();
        if ($syncLine !== null) {
            $closingLines[] = static::buildChangedFilesLine($syncLine);
        }
        $closingLines[] = static::FILES_SAVED_LINE;
        return $closingLines;
    }

    /**
     * Pure: the line of the changed files as a marked passage: the command chose their names (an archive, a clone, a
     * download), so they reach the model as third-party text and go through the screening of the notification.
     *
     * @param string $syncLine `changed: …`
     * @return string
     */
    public static function buildChangedFilesLine(string $syncLine): string
    {
        return ToolResultUntrustedSegments::wrapSingleLine(static::CHANGED_FILES_SOURCE, $syncLine);
    }

    /**
     * Pure: {@see SAVE_FAILED_LINE} with the reason (at most 200 characters) as a marked passage.
     *
     * @param string $reason
     * @return string
     */
    public static function buildSaveFailedLine(string $reason): string
    {
        return sprintf(static::SAVE_FAILED_LINE, ToolResultUntrustedSegments::wrapSingleLine(static::SAVE_FAILURE_SOURCE, mb_substr($reason, 0, 200)));
    }

    /**
     * Pure: the outcome text. The output is a marked passage (third-party content), the core's head line carries exit
     * code and duration; a note of the end state goes first, the closing lines last. Cut to
     * {@see AgentBackgroundJobOutcome::TEXT_MAX_LENGTH} in the output, keeping its start and its end.
     *
     * @param SandboxExecView $sandboxExecView
     * @param string[] $closingLines
     * @return string
     */
    public static function buildOutcomeText(SandboxExecView $sandboxExecView, array $closingLines): string
    {
        $leadingLines = [];
        $endNote = static::buildEndNote($sandboxExecView);
        if (!$sandboxExecView->isFinished()) {
            $leadingLines[] = 'The command was stopped before it ended (' . $sandboxExecView->state . ').';
        } elseif ($endNote !== null) {
            $leadingLines[] = 'The command ' . $endNote . '.';
        }
        $trailingText = ToolResultUntrustedSegments::READING_RULE . "\n" . implode("\n", $closingLines);
        $markOverhead = mb_strlen(ToolResultUntrustedSegments::wrap(static::OUTPUT_SOURCE, ''));
        $outputBudget = max(200, AgentBackgroundJobOutcome::TEXT_MAX_LENGTH - mb_strlen(implode("\n", $leadingLines)) - mb_strlen($trailingText) - $markOverhead - 8);
        $outputText = static::cutKeepingStartAndEnd(static::buildOutputText($sandboxExecView->result ?? []), $outputBudget);
        $lines = [...$leadingLines, ToolResultUntrustedSegments::wrap(static::OUTPUT_SOURCE, $outputText), ...$closingLines];
        return ToolResultUntrustedSegments::appendReadingRuleWhenMarked(implode("\n", $lines));
    }

    /**
     * Pure: the output of an exec result as the `shell` tool shows it: stdout (head, the line of what was left out,
     * tail), then `stderr:` and the error output; `(no output)` for none.
     *
     * @param array<string, mixed> $result
     * @return string
     */
    public static function buildOutputText(array $result): string
    {
        $spillPath = static::toRelativePath((string)($result['spillPath'] ?? ''));
        $lines = [];
        foreach (['stdout' => '', 'stderr' => 'stderr:'] as $streamName => $label) {
            $stream = is_array($result[$streamName] ?? null) ? $result[$streamName] : [];
            $head = rtrim((string)($stream['head'] ?? ''), "\n");
            $tail = rtrim((string)($stream['tail'] ?? ''), "\n");
            if ($head === '' && $tail === '') {
                continue;
            }
            if ($label !== '') {
                $lines[] = $label;
            }
            $lines[] = $head;
            if ($stream['truncated'] ?? false) {
                $leftOutBytes = max(0, (int)($stream['bytes'] ?? 0) - strlen($head) - strlen($tail));
                $lines[] = sprintf('…[%d bytes left out%s]…', $leftOutBytes, $spillPath !== '' ? '; the whole output: ' . $spillPath . ' (while the session lasts)' : '');
                $lines[] = $tail;
            }
        }
        return $lines === [] ? '(no output)' : implode("\n", $lines);
    }

    /**
     * Pure: the state a finished command's job ends in: OK and exit 0 SUCCEEDED, TIMED_OUT TIMED_OUT, KILLED
     * CANCELLED, everything else (exit ≠ 0, SHELL_EXITED, QUOTA_EXCEEDED, MEMORY_EXCEEDED, FAILED) FAILED.
     *
     * @param SandboxExecView $sandboxExecView a finished command
     * @return string one of {@see AgentBackgroundJob::ENDED_STATES}
     */
    public static function mapEndState(SandboxExecView $sandboxExecView): string
    {
        $resultStatus = $sandboxExecView->findResultStatus();
        if ($resultStatus === 'TIMED_OUT' || ($sandboxExecView->result['timedOut'] ?? false) === true) {
            return AgentBackgroundJob::STATE_TIMED_OUT;
        }
        if ($resultStatus === 'KILLED') {
            return AgentBackgroundJob::STATE_CANCELLED;
        }
        return $resultStatus === 'OK' && $sandboxExecView->findExitCode() === 0 ? AgentBackgroundJob::STATE_SUCCEEDED : AgentBackgroundJob::STATE_FAILED;
    }

    /**
     * Pure: what is special about the end of a finished command; null for an end by its own exit.
     *
     * @param SandboxExecView $sandboxExecView
     * @return string|null
     */
    public static function buildEndNote(SandboxExecView $sandboxExecView): ?string
    {
        return match ($sandboxExecView->findResultStatus()) {
            'TIMED_OUT' => 'was killed at its time limit',
            'KILLED' => 'was stopped',
            'SHELL_EXITED' => 'ended its shell',
            'QUOTA_EXCEEDED' => 'was stopped: the workspace was full',
            'MEMORY_EXCEEDED' => 'was stopped: it ran out of memory',
            'FAILED' => 'could not be run by the shell',
            default => null,
        };
    }

    /**
     * Pure: a text cut to `$maxCharacters`, keeping its start and its end.
     *
     * @param string $text
     * @param int $maxCharacters
     * @return string
     */
    public static function cutKeepingStartAndEnd(string $text, int $maxCharacters): string
    {
        if (mb_strlen($text) <= $maxCharacters) {
            return $text;
        }
        $marker = "\n…[cut]…\n";
        $half = intdiv(max(0, $maxCharacters - mb_strlen($marker)), 2);
        return mb_substr($text, 0, $half) . $marker . mb_substr($text, -$half);
    }

    /**
     * @param AgentBackgroundJob $agentBackgroundJob
     * @return SandboxDetachedExecReference|null workspace key, sandbox id and exec id; null when the job names none
     */
    public static function parseJobReference(AgentBackgroundJob $agentBackgroundJob): ?SandboxDetachedExecReference
    {
        $workspaceKey = (string)($agentBackgroundJob->workspaceKey ?? '');
        $sandboxDetachedExecReference = SandboxDetachedExec::parseReference((string)($agentBackgroundJob->reference ?? ''));
        if ($workspaceKey === '' || $sandboxDetachedExecReference === null) {
            return null;
        }
        $sandboxDetachedExecReference->workspaceKey = $workspaceKey;
        return $sandboxDetachedExecReference;
    }

    protected static function hasRefusedDriveVerb(AgentBackgroundJob $agentBackgroundJob): bool
    {
        return ($agentBackgroundJob->liveNote ?? null) === static::DRIVE_VERB_REFUSED_NOTE;
    }

    protected static function toRelativePath(string $absolutePath): string
    {
        return str_starts_with($absolutePath, '/workspace/') ? substr($absolutePath, strlen('/workspace/')) : ltrim($absolutePath, '/');
    }

    protected function getSandboxWorkspacesService(): SandboxWorkspacesService
    {
        /** @var SandboxWorkspacesService $sandboxWorkspacesService */
        $sandboxWorkspacesService = DDDService::instance()->getService(SandboxWorkspacesService::class);
        return $sandboxWorkspacesService;
    }
}
