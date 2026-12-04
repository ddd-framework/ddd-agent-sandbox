<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Presentation;

use DDD\Domain\AI\Entities\Conversations\Agent\AgentToolCallProvenance;
use DDD\Domain\AI\Entities\Conversations\BackgroundJobs\AgentBackgroundJobAdmission;
use DDD\Domain\AI\Entities\Sandboxes\SandboxCommandRun;
use DDD\Domain\AI\Entities\Sandboxes\SandboxDetachedExec;
use DDD\Domain\AI\Entities\Sandboxes\SandboxJobRead;
use DDD\Domain\AI\Entities\Sandboxes\SandboxSession;
use DDD\Domain\AI\Entities\Sandboxes\SandboxShellResultReader;
use DDD\Domain\AI\Exceptions\Conversations\AgentRunClaimLostException;
use DDD\Domain\AI\Services\Sandboxes\Agents\BackgroundJobs\SandboxExecBackgroundJobProviderService;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Domain\AI\Exceptions\Conversations\AgentToolCallRefusedTemporarilyException;
use DDD\Infrastructure\Exceptions\BadRequestException;
use DDD\Infrastructure\Exceptions\ConflictException;
use DDD\Presentation\Mcp\Client\Sandbox\Dtos\ShellRequestDto;
use DDD\Presentation\Mcp\Client\Sandbox\SandboxShellMCPPackage;
use DDD\Tests\AgentSandbox\Fakes\SandboxShellMCPPackageWithoutWorkspaceClaim;
use DDD\Tests\AgentSandbox\Fakes\ScriptedSandboxWorkspacesService;
use DDD\Tests\AgentSandbox\Fakes\Service\ServiceTransportSandboxWorkspacesService;
use PHPUnit\Framework\TestCase;

/**
 * The `shell` tool where commands can run on in the background: the service transport (real client and transport,
 * the sandbox service in memory), the core's background jobs as a fake. Each case of the detaching table, the answer
 * texts, the limit of two, a stopped turn, the stop by jobId, and background true over both transports.
 */
class SandboxShellDetachingTest extends TestCase
{
    protected ServiceTransportSandboxWorkspacesService $sandboxWorkspacesService;

    protected SandboxShellMCPPackageWithoutWorkspaceClaim $sandboxShellMCPPackage;

    protected function setUp(): void
    {
        $this->sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $this->sandboxWorkspacesService->testableSandboxServiceRunnerTransportService->secondsPerCall = 10.0;
        $this->sandboxWorkspacesService->createWorkspaceFromFiles('space-7', ['NOTES.md' => "# notes\n"]);
        $this->sandboxShellMCPPackage = new SandboxShellMCPPackageWithoutWorkspaceClaim();
    }

    public function testACommandStillRunningAfterThirtySecondsBecomesAJobAndTheAnswerSaysSo(): void
    {
        $fakeService = $this->sandboxWorkspacesService->fakeSandboxServiceHandler;
        $fakeAgentBackgroundJobsService = $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService;

        $responseDto = $this->runShell(['command' => 'sleep 40 && npm run build']);
        $answer = $responseDto->toLlmMarkdown();

        $execId = (string)array_key_first($fakeService->longExecsById);
        $sandboxId = (string)$fakeService->findSandboxIdOfKey('space-7');
        $shellName = $this->sandboxWorkspacesService->findDetachedExecs('space-7')->findByExecId($execId)->shellName;
        $expectedLines = [
            'still running after 30 s · job #12 · cwd /workspace/work/c12',
            '(no output yet)',
            'Still running in the background as job #12 (limit 600 s). Its result is NOT available yet. Its end wakes you in this conversation by itself, with the result: do not wait for it and do not check on it (no status reads, no wake_me for it). Go on with other work, or end your reply now telling the owner in one sentence that it still runs. Never report it as finished.',
            'Until it ends shell `' . $shellName . '` is busy: your next commands run in another shell, in the same directory; variables you exported are not set there. `drive` verbs inside this command are refused from now on: run `drive commit` as its own command.',
        ];
        foreach ($expectedLines as $expectedLine) {
            self::assertStringContainsString($expectedLine, $answer);
        }
        self::assertSame([['kind' => SandboxExecBackgroundJobProviderService::KIND, 'detachesRunningCall' => true]], $fakeAgentBackgroundJobsService->admissionCalls);
        $agentBackgroundJobStart = $fakeAgentBackgroundJobsService->starts[0];
        self::assertSame(SandboxExecBackgroundJobProviderService::KIND, $agentBackgroundJobStart->kind);
        self::assertSame($sandboxId . ':' . $execId, $agentBackgroundJobStart->reference);
        self::assertSame('sleep 40 && npm run build', $agentBackgroundJobStart->label);
        self::assertSame('space-7', $agentBackgroundJobStart->workspaceKey);
        self::assertSame(600, $this->findLastExecStartBody()['timeoutSeconds'], 'the runner\'s limit is the job limit');
        self::assertSame(12, (int)$this->readField($responseDto, 'backgroundJobId'));
        self::assertSame($execId, $this->readField($responseDto, 'jobId'));
        self::assertSame('running', $this->readField($responseDto, 'jobState'));
        self::assertSame('running', $fakeService->longExecsById[$execId]['state']);

        $reader = SandboxShellResultReader::read($answer);
        self::assertSame(SandboxShellResultReader::KIND_JOB_DETACHED, $reader->kind);
        self::assertSame('#12', $reader->jobId);
        self::assertSame('running', $reader->jobState);
        self::assertSame('', $reader->output);
        self::assertStringStartsWith(SandboxShellResultReader::DETACHED_ANSWER_LINE_PREFIX, $reader->noteLines[0]);
    }

    public function testAnExplicitTimeoutStaysTheLimitOfTheJob(): void
    {
        $answer = $this->runShell(['command' => 'sleep 40', 'timeoutSeconds' => 300])->toLlmMarkdown();

        self::assertStringContainsString('as job #12 (limit 300 s)', $answer);
        $agentBackgroundJobStart = $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->starts[0];
        self::assertGreaterThanOrEqual(300 + 60, $agentBackgroundJobStart->deadlineAt->getTimestamp() - time());
    }

    public function testACommandThatEndsWithinTheWindowIsAnsweredAsBeforeWithoutAJob(): void
    {
        $answer = $this->runShell(['command' => 'echo hi > out/a.txt'])->toLlmMarkdown();

        self::assertMatchesRegularExpression('/^exit 0 · 0\.0 s · cwd /m', $answer);
        self::assertSame([], $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->starts);
    }

    public function testACallTheCoreDoesNotAdmitRunsInTheForegroundAsBefore(): void
    {
        $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->refusalOfDetaching = AgentBackgroundJobAdmission::REFUSAL_REASON_DELEGATION_CHILD;

        $answer = $this->runShell(['command' => 'ls'])->toLlmMarkdown();

        self::assertMatchesRegularExpression('/^exit 0 · /m', $answer);
        self::assertSame([], $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->starts);
        $execStart = $this->findLastExecStartBody();
        self::assertSame(60, $execStart['timeoutSeconds'], 'the foreground limit');
    }

    public function testAWorkspaceWithoutBackgroundWorkRunsInTheForeground(): void
    {
        $this->sandboxShellMCPPackage->allowsBackgroundJobs = false;

        $answer = $this->runShell(['command' => 'ls'])->toLlmMarkdown();

        self::assertMatchesRegularExpression('/^exit 0 · /m', $answer);
        self::assertSame([], $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->admissionCalls, 'the core is not asked');
    }

    public function testTheNextCommandNamesTheShellThatIsBusyWithTheJob(): void
    {
        $this->runShell(['command' => 'sleep 40']);
        $busyShellName = $this->sandboxWorkspacesService->findDetachedExecs('space-7')->first()->shellName;

        $answer = $this->runShell(['command' => 'ls'])->toLlmMarkdown();

        self::assertMatchesRegularExpression('/^Ran in \S+: shell ' . preg_quote($busyShellName, '/') . ' is busy with background job #12 \(same directory; exported variables are not set here\)\.$/m', $answer);
    }

    public function testAtMostTwoCommandsRunInTheBackground(): void
    {
        $this->runShell(['command' => 'sleep 40']);
        $this->runShell(['command' => 'sleep 50']);
        self::assertSame(2, $this->sandboxWorkspacesService->countDetachedExecsOfConversation('space-7', 'c12'));

        try {
            $this->runShell(['command' => 'sleep 60', 'background' => true]);
            self::fail('no refusal');
        } catch (BadRequestException $badRequestException) {
            self::assertSame('Two commands already run in the background (#12, #13): wait for one or stop one before another long command. Nothing was run.', $badRequestException->getMessage());
            self::assertInstanceOf(AgentToolCallRefusedTemporarilyException::class, $badRequestException, 'refused for now: a place frees up when one ends');
        }

        // without background true it runs in the foreground, in the third shell
        $answer = $this->runShell(['command' => 'ls'])->toLlmMarkdown();
        self::assertMatchesRegularExpression('/^exit 0 · /m', $answer);
        self::assertCount(2, $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->starts);
    }

    /**
     * The shells belong to the workspace that the conversations of an account share: once two commands of other
     * conversations run in the background, a long command runs in the foreground, so the last shell stays free
     * (otherwise four jobs of three conversations took every shell, and every other command failed as busy).
     */
    public function testTheLastShellOfASharedWorkspaceStaysFreeForCommandsThatEndQuickly(): void
    {
        $this->sandboxShellMCPPackage->conversationKey = 'c31';
        $this->runShell(['command' => 'sleep 40']);
        $this->sandboxShellMCPPackage->conversationKey = 'c32';
        $this->runShell(['command' => 'sleep 50']);
        $this->sandboxShellMCPPackage->conversationKey = 'c12';

        try {
            $this->runShell(['command' => 'sleep 60', 'background' => true]);
            self::fail('no refusal');
        } catch (BadRequestException $badRequestException) {
            self::assertStringStartsWith(SandboxShellMCPPackage::WORKSPACE_BACKGROUND_LIMIT_TEXT . ' Nothing was run', $badRequestException->getMessage());
            self::assertStringEndsWith('only if it ends within 30 s.', $badRequestException->getMessage());
            self::assertInstanceOf(AgentToolCallRefusedTemporarilyException::class, $badRequestException, 'refused for now: a shell frees up when its command ends');
        }
        $answer = $this->runShell(['command' => 'ls', 'timeoutSeconds' => 180])->toLlmMarkdown();
        self::assertMatchesRegularExpression('/^exit 0 · /m', $answer);
        $execBodies = array_values(array_filter(
            array_column($this->sandboxWorkspacesService->fakeSandboxServiceHandler->requests, 'body'),
            static fn(mixed $body): bool => is_array($body) && ($body['command'] ?? null) === 'ls'
        ));
        self::assertNotSame([], $execBodies);
        self::assertSame(SandboxShellMCPPackage::WORKSPACE_LIMIT_FOREGROUND_TIMEOUT_SECONDS, end($execBodies)['timeoutSeconds'] ?? null, 'the last shell runs a foreground command at most 30 s');
        // a long command there is killed after 30 s: its advice points to the limit, not to `background: true`
        $timedOutAnswer = $this->runShell(['command' => 'timeout-probe'])->toLlmMarkdown();
        self::assertStringContainsString('TIMED OUT after 30 s: the command was killed. It could not run in the background either', $timedOutAnswer);
        self::assertStringNotContainsString('Run long work with background: true', $timedOutAnswer);
        self::assertStringContainsString(SandboxShellMCPPackage::WORKSPACE_BACKGROUND_LIMIT_TEXT, $timedOutAnswer);
        self::assertCount(2, $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->starts);
    }

    public function testAMarkWithoutAnUnreportedJobIsDroppedAndDoesNotCount(): void
    {
        $this->runShell(['command' => 'sleep 40']);
        $this->runShell(['command' => 'sleep 50']);
        $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->jobsById[12]->reportedAt = new \DDD\Infrastructure\Base\DateTime\DateTime();
        $this->ageMarks(SandboxDetachedExec::REGISTRATION_GRACE_SECONDS + 1);

        $answer = $this->runShell(['command' => 'sleep 60'])->toLlmMarkdown();

        self::assertStringContainsString('as job #14', $answer);
        self::assertSame(2, $this->sandboxWorkspacesService->countDetachedExecsOfConversation('space-7', 'c12'));
    }

    /**
     * A mark is written before its job is registered: another conversation that counts the workspace in between leaves
     * a young mark without a job alone and counts it (a dropped mark left the registered job without its place and
     * without the idle guard).
     */
    public function testAYoungMarkWithoutAJobIsKeptAndTakesAPlaceOfTheWorkspace(): void
    {
        $sandboxId = $this->startSessionWithoutJobs();
        $this->sandboxWorkspacesService->rememberDetachedExec('space-7', SandboxDetachedExec::create('x_90', $sandboxId, 'c-31', 'c31', time() - 5, time() + 600));
        $this->sandboxWorkspacesService->rememberDetachedExec('space-7', SandboxDetachedExec::create('x_91', $sandboxId, 'c-32', 'c32', time() - 5, time() + 600));

        try {
            $this->runShell(['command' => 'sleep 60', 'background' => true]);
            self::fail('no refusal');
        } catch (BadRequestException $badRequestException) {
            self::assertStringStartsWith(SandboxShellMCPPackage::WORKSPACE_BACKGROUND_LIMIT_TEXT, $badRequestException->getMessage());
        }
        self::assertNotNull($this->sandboxWorkspacesService->findDetachedExecs('space-7')->findByExecId('x_90'), 'the young mark stays');

        $this->ageMarks(SandboxDetachedExec::REGISTRATION_GRACE_SECONDS + 1);
        $answer = $this->runShell(['command' => 'sleep 60', 'background' => true])->toLlmMarkdown();
        self::assertStringContainsString('started in the background · job #12', $answer, 'old marks without a job are dropped');
        self::assertNull($this->sandboxWorkspacesService->findDetachedExecs('space-7')->findByExecId('x_90'));
    }

    /**
     * The place of the workspace's limit is counted and reserved in one write before the command starts: while two
     * places are reserved (two conversations in their windows), a third command is not detachable. The mark of a
     * detached command takes over its place; a command that ended in its window gives it back.
     */
    /**
     * The first commands of a fresh workspace (no session yet) count against the limit like every later one: otherwise
     * three conversations that start before the first session exists all detach and take every shell.
     */
    public function testWithoutASessionThePlaceIsCountedAndKept(): void
    {
        self::assertNull($this->sandboxWorkspacesService->findSession('space-7'), 'a fresh workspace');
        $isInUse = static fn(SandboxDetachedExec $sandboxDetachedExec): bool => true;

        $firstPlace = $this->sandboxWorkspacesService->reserveDetachedExecPlace('space-7', 'c31', 2, 90, $isInUse);
        $secondPlace = $this->sandboxWorkspacesService->reserveDetachedExecPlace('space-7', 'c32', 2, 90, $isInUse);

        self::assertNotNull($firstPlace);
        self::assertNotNull($secondPlace);
        self::assertNotSame('', $firstPlace->sandboxId, 'kept in the session it claimed');
        self::assertNull($this->sandboxWorkspacesService->reserveDetachedExecPlace('space-7', 'c33', 2, 90, $isInUse), 'the third finds both places taken');
    }

    public function testThePlaceOfTheWorkspaceLimitIsReservedBeforeTheCommandStarts(): void
    {
        $this->startSessionWithoutJobs();
        $isInUse = static fn(SandboxDetachedExec $sandboxDetachedExec): bool => true;
        $firstPlace = $this->sandboxWorkspacesService->reserveDetachedExecPlace('space-7', 'c31', 2, 90, $isInUse);
        $secondPlace = $this->sandboxWorkspacesService->reserveDetachedExecPlace('space-7', 'c32', 2, 90, $isInUse);
        self::assertNotNull($firstPlace);
        self::assertNotNull($secondPlace);
        self::assertNull($this->sandboxWorkspacesService->reserveDetachedExecPlace('space-7', 'c33', 2, 90, $isInUse), 'the third finds both places taken');
        $this->sandboxWorkspacesService->forgetDetachedExec('space-7', $firstPlace->sandboxId, $firstPlace->execId);
        $this->sandboxWorkspacesService->forgetDetachedExec('space-7', $secondPlace->sandboxId, $secondPlace->execId);

        $this->runShell(['command' => 'echo hi > out/a.txt']);
        self::assertSame([], $this->findReservedPlaceIds(), 'a command that ended in its window gives its place back');

        $responseDto = $this->runShell(['command' => 'sleep 40']);
        self::assertSame([], $this->findReservedPlaceIds(), 'the mark of the detached command took over its place');
        self::assertNotNull($this->sandboxWorkspacesService->findDetachedExecs('space-7')->findByExecId((string)$this->readField($responseDto, 'jobId')));
    }

    /**
     * A command whose in-session CLI still waits for the host after the window (no live store answers it) is no end:
     * it runs on as a job (its provider refuses the requests) instead of being answered as a foreground result that
     * left it running unobserved in its shell.
     */
    public function testACommandThatStillWaitsForTheHostAfterTheWindowBecomesAJob(): void
    {
        $fakeService = $this->sandboxWorkspacesService->fakeSandboxServiceHandler;

        $responseDto = $this->runShell(['command' => 'drive-wait commit']);

        $execId = (string)$this->readField($responseDto, 'jobId');
        self::assertSame(12, (int)$this->readField($responseDto, 'backgroundJobId'));
        self::assertSame('running', $this->readField($responseDto, 'jobState'));
        self::assertNotNull($this->sandboxWorkspacesService->findDetachedExecs('space-7')->findByExecId($execId));
        self::assertSame([], $fakeService->killedExecIds);
        self::assertSame(SandboxShellResultReader::KIND_JOB_DETACHED, SandboxShellResultReader::read($responseDto->toLlmMarkdown())->kind);
    }

    /** A registration that fails before the job is stored (a database error): the command is killed, its mark dropped, the failure goes on as it was. */
    public function testAFailedRegistrationKillsTheCommandAndKeepsItsFailure(): void
    {
        $fakeService = $this->sandboxWorkspacesService->fakeSandboxServiceHandler;
        $registrationFailure = new \RuntimeException('the database went away');
        $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->failureBeforeInsert = $registrationFailure;

        try {
            $this->runShell(['command' => 'sleep 40'], null, $this->rootProvenance());
            self::fail('no failure');
        } catch (\RuntimeException $runtimeException) {
            self::assertSame($registrationFailure, $runtimeException);
        }

        self::assertCount(1, $fakeService->killedExecIds);
        self::assertSame(0, $this->sandboxWorkspacesService->findDetachedExecs('space-7')->count(), 'no mark, no reserved place');
    }

    /** A job the core stored before its start failed is stopped as by the agent (its provider kills the command); the failure goes on. */
    public function testAJobStoredBeforeItsStartFailedIsStoppedAsByTheAgent(): void
    {
        $registrationFailure = new \RuntimeException('the first check could not be queued');
        $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->failureAfterInsert = $registrationFailure;

        try {
            $this->runShell(['command' => 'sleep 40'], null, $this->rootProvenance());
            self::fail('no failure');
        } catch (\RuntimeException $runtimeException) {
            self::assertSame($registrationFailure, $runtimeException);
        }

        self::assertSame([12], $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->stoppedJobIds);
    }

    /** The mark of a command could not be kept (its lock stayed busy): the command is killed in the same call, the failure goes on. */
    public function testAMarkThatCannotBeKeptKillsTheCommand(): void
    {
        $sandboxWorkspacesService = new class extends ServiceTransportSandboxWorkspacesService {
            public function rememberDetachedExec(string $workspaceKey, SandboxDetachedExec $sandboxDetachedExec, ?string $replacedExecId = null): void
            {
                throw new ConflictException('the marks stayed locked');
            }
        };
        $sandboxWorkspacesService->testableSandboxServiceRunnerTransportService->secondsPerCall = 10.0;
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-7', ['NOTES.md' => "# notes\n"]);
        $this->sandboxWorkspacesService = $sandboxWorkspacesService;

        try {
            $this->runShell(['command' => 'sleep 40'], null, $this->rootProvenance());
            self::fail('no failure');
        } catch (ConflictException $conflictException) {
            self::assertSame('the marks stayed locked', $conflictException->getMessage());
        }

        self::assertCount(1, $sandboxWorkspacesService->fakeSandboxServiceHandler->killedExecIds);
        self::assertSame([], $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->starts, 'nothing is registered');
    }

    public function testATurnStoppedDuringTheWindowKillsTheCommand(): void
    {
        $fakeService = $this->sandboxWorkspacesService->fakeSandboxServiceHandler;
        $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->loseClaimAtStart = true;

        try {
            $this->runShell(['command' => 'sleep 40']);
            self::fail('no exception');
        } catch (AgentRunClaimLostException) {
        }

        $execId = (string)array_key_first($fakeService->longExecsById);
        self::assertSame([$execId], $fakeService->killedExecIds);
        self::assertSame(0, $this->sandboxWorkspacesService->findDetachedExecs('space-7')->count());
    }

    public function testARefusedJobKillsTheCommandAndSaysWhy(): void
    {
        $fakeService = $this->sandboxWorkspacesService->fakeSandboxServiceHandler;
        $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->refuseAtStart = true;

        try {
            $this->runShell(['command' => 'sleep 40']);
            self::fail('no refusal');
        } catch (BadRequestException $badRequestException) {
            self::assertSame('Too many background jobs run in this conversation. The command ran 30 s and was stopped; nothing runs in the background. Check what it left and split it into shorter steps.', $badRequestException->getMessage());
        }
        self::assertCount(1, $fakeService->killedExecIds);
    }

    /** The fake core only stamps the stop; the real one's provider kills the command (`cancel()`). */
    public function testKillJobStopsTheJobOfTheCommandAsTheAgent(): void
    {
        $responseDto = $this->runShell(['command' => 'sleep 40'], null, $this->rootProvenance());
        $execId = (string)$this->readField($responseDto, 'jobId');

        $answer = $this->runShell(['jobId' => $execId, 'killJob' => true], null, $this->rootProvenance())->toLlmMarkdown();

        self::assertSame([12], $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->stoppedJobIds);
        self::assertStringContainsString('Background job #12 «sleep 40» stopped after', $answer);
    }

    /**
     * Another conversation of the shared workspace names the exec id of a command that runs as a job of this one: the
     * call is refused, the job is not stopped (its conversation waits for its end) and the runner kills nothing.
     */
    public function testKillJobOnACommandOfAnotherConversationIsRefusedAndStopsNothing(): void
    {
        $fakeService = $this->sandboxWorkspacesService->fakeSandboxServiceHandler;
        $responseDto = $this->runShell(['command' => 'sleep 40'], null, $this->rootProvenance());
        $execId = (string)$this->readField($responseDto, 'jobId');

        foreach ([$this->provenanceOfAnotherRoot(), new AgentToolCallProvenance()] as $otherProvenance) {
            try {
                $this->runShell(['jobId' => $execId, 'killJob' => true], null, $otherProvenance);
                self::fail('no refusal');
            } catch (BadRequestException $badRequestException) {
                self::assertSame('Background job ' . $execId . ' belongs to another conversation that shares this workspace: only that conversation can read or stop it. Nothing was done.', $badRequestException->getMessage());
            }
        }

        self::assertSame([], $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->stoppedJobIds);
        self::assertSame([], $fakeService->killedExecIds);
        self::assertSame('running', $fakeService->longExecsById[$execId]['state']);
    }

    /**
     * The model names the job by the number the answer printed (`job #12`): `shell {"jobId": "12"}` reads the job of the
     * conversation, says it still runs and that its end is notified, and asks the runner nothing (asked,
     * the runner answered "No background job 12 … Start it again" and the model began to wait with wake-ups).
     */
    public function testTheJobNumberOfTheAnswerNamesTheJobAndTheAnswerNeverInvitesPolling(): void
    {
        $this->runShell(['command' => 'sleep 40'], null, $this->rootProvenance());

        $responseDto = $this->runShell(['jobId' => '#12'], null, $this->rootProvenance());

        self::assertStringContainsString('Background job #12 «sleep 40» still runs', $responseDto->toLlmMarkdown());
        self::assertStringContainsString('its end wakes you in this conversation by itself, with the result. Do not ask again and set no wake_me for it', $responseDto->toLlmMarkdown());
        self::assertSame('12', (string)$this->readField($responseDto, 'backgroundJobId'));
        self::assertSame('running', $this->readField($responseDto, 'jobState'));
        self::assertSame([], $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->stoppedJobIds);
    }

    /** The fake core only stamps the stop; the real one's provider kills the command (`cancel()`). */
    public function testKillJobWithTheJobNumberStopsTheJobAsTheAgent(): void
    {
        $this->runShell(['command' => 'sleep 40'], null, $this->rootProvenance());

        $responseDto = $this->runShell(['jobId' => '12', 'killJob' => true], null, $this->rootProvenance());

        self::assertSame([12], $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->stoppedJobIds);
        self::assertStringContainsString('Background job #12 «sleep 40» stopped after', $responseDto->toLlmMarkdown());
        self::assertStringContainsString('no notification follows', $responseDto->toLlmMarkdown());
        self::assertSame('cancelled', $this->readField($responseDto, 'jobState'));
    }

    public function testAJobNumberOfAnotherConversationOfTheWorkspaceIsRefusedAndStopsNothing(): void
    {
        $this->runShell(['command' => 'sleep 40'], null, $this->rootProvenance());

        try {
            $this->runShell(['jobId' => '12', 'killJob' => true], null, $this->provenanceOfAnotherRoot());
            self::fail('no refusal');
        } catch (BadRequestException $badRequestException) {
            self::assertStringStartsWith('Background job 12 belongs to another conversation that shares this workspace', $badRequestException->getMessage());
        }
        self::assertSame([], $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->stoppedJobIds);
    }

    /** A job number of another workspace is no job here: the runner is asked for a job of that id, as before. */
    public function testAJobNumberOfAnotherWorkspaceIsNoJobOfThisOne(): void
    {
        $this->runShell(['command' => 'sleep 40'], null, $this->rootProvenance());
        $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->jobsById[12]->workspaceKey = 'space-8';

        try {
            $this->runShell(['jobId' => '12'], null, $this->provenanceOfAnotherRoot());
            self::fail('no refusal');
        } catch (BadRequestException $badRequestException) {
            self::assertStringStartsWith('No background job 12 in this workspace session', $badRequestException->getMessage());
        }
    }

    public function testBackgroundTrueOnTheServiceTransportIsAnsweredAfterFiveSeconds(): void
    {
        $fakeAgentBackgroundJobsService = $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService;

        $answer = $this->runShell(['command' => 'sleep 400', 'background' => true])->toLlmMarkdown();

        self::assertMatchesRegularExpression('/^started in the background · job #12 · cwd \S+$/m', $answer);
        self::assertSame([['kind' => SandboxExecBackgroundJobProviderService::KIND, 'detachesRunningCall' => false]], $fakeAgentBackgroundJobsService->admissionCalls);
        self::assertSame(5, $this->findLastExecStartBody()['waitSeconds']);
        self::assertSame(SandboxShellResultReader::KIND_JOB_DETACHED, SandboxShellResultReader::read($answer)->kind);
    }

    public function testBackgroundTrueOnTheDirectTransportBecomesAJobAfterItsFirstRead(): void
    {
        $scriptedSandboxWorkspacesService = new ScriptedSandboxWorkspacesService();
        $scriptedSandboxWorkspacesService->scriptedSession = new SandboxSession();
        $scriptedSandboxWorkspacesService->scriptedSession->workspaceKey = 'space-7';
        $scriptedSandboxWorkspacesService->scriptedSession->sessionId = 'session-1';
        $scriptedSandboxWorkspacesService->scriptedCommandRun = new SandboxCommandRun();
        $scriptedSandboxWorkspacesService->scriptedCommandRun->execAnswer = ['jobId' => 'j-4f2a', 'state' => 'running', 'cwd' => '/workspace/work/c12'];
        $scriptedSandboxWorkspacesService->scriptedJobRead = new SandboxJobRead();
        $scriptedSandboxWorkspacesService->scriptedJobRead->jobAnswer = ['state' => 'running', 'durationMs' => 5000, 'stdout' => ['head' => "epoch 1\n", 'tail' => '']];

        $answer = $this->runShell(['command' => 'python3 train.py', 'background' => true], $scriptedSandboxWorkspacesService)->toLlmMarkdown();

        self::assertSame([5], $this->sandboxShellMCPPackage->pausedSeconds);
        self::assertStringContainsString('started in the background · job #12 · cwd /workspace/work/c12', $answer);
        self::assertStringContainsString('epoch 1', $answer);
        self::assertStringContainsString('Still running in the background as job #12 (limit 600 s).', $answer);
        self::assertSame('session-1:j-4f2a', $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->starts[0]->reference);
    }

    public function testBackgroundTrueOnTheDirectTransportThatEndedIsAnsweredWithItsResult(): void
    {
        $scriptedSandboxWorkspacesService = new ScriptedSandboxWorkspacesService();
        $scriptedSandboxWorkspacesService->scriptedCommandRun = new SandboxCommandRun();
        $scriptedSandboxWorkspacesService->scriptedCommandRun->execAnswer = ['jobId' => 'j-4f2b', 'state' => 'running'];
        $scriptedSandboxWorkspacesService->scriptedJobRead = new SandboxJobRead();
        $scriptedSandboxWorkspacesService->scriptedJobRead->jobAnswer = ['state' => 'finished', 'exitCode' => 0, 'durationMs' => 3000, 'stdout' => ['head' => "ok\n", 'tail' => '']];

        $answer = $this->runShell(['command' => 'make', 'background' => true], $scriptedSandboxWorkspacesService)->toLlmMarkdown();

        $reader = SandboxShellResultReader::read($answer);
        self::assertSame(SandboxShellResultReader::KIND_JOB_READ, $reader->kind);
        self::assertSame(0, $reader->exitCode);
        self::assertSame([], $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->starts);
    }

    public function testBackgroundTrueOnTheDirectTransportWithoutAdmissionAnswersTheJobIdAsBefore(): void
    {
        $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->admission = AgentBackgroundJobAdmission::refused(AgentBackgroundJobAdmission::REFUSAL_REASON_NO_STORED_CONVERSATION, 'no');
        $scriptedSandboxWorkspacesService = new ScriptedSandboxWorkspacesService();
        $scriptedSandboxWorkspacesService->scriptedCommandRun = new SandboxCommandRun();
        $scriptedSandboxWorkspacesService->scriptedCommandRun->execAnswer = ['jobId' => 'j-4f2c', 'state' => 'running'];

        $answer = $this->runShell(['command' => 'make', 'background' => true], $scriptedSandboxWorkspacesService)->toLlmMarkdown();

        self::assertSame(SandboxShellResultReader::KIND_JOB_STARTED, SandboxShellResultReader::read($answer)->kind);
        self::assertSame([], $this->sandboxShellMCPPackage->pausedSeconds);
    }

    /**
     * A limit of the conversation refuses an explicit background start on both transports, and nothing runs (otherwise,
     * with `maxJobsPerOwnerTurn` reached, the command started as a plain runner job without a notification).
     */
    public function testALimitOfTheConversationRefusesAnExplicitBackgroundStartAndRunsNothing(): void
    {
        $refusal = AgentBackgroundJobAdmission::refused(AgentBackgroundJobAdmission::REFUSAL_REASON_OWNER_TURN_JOBS, 'Not started: this conversation started 3 background jobs and wake-ups since the owner\'s last message.');
        $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->admission = $refusal;
        try {
            $this->runShell(['command' => 'sleep 90', 'background' => true]);
            self::fail('no refusal on the service transport');
        } catch (BadRequestException $badRequestException) {
            self::assertSame($refusal->refusalText . ' Nothing was run.', $badRequestException->getMessage());
            self::assertNotInstanceOf(AgentToolCallRefusedTemporarilyException::class, $badRequestException, 'the jobs since the owner\'s message stay used for the turn');
        }
        self::assertSame([], $this->findLastExecStartBody(), 'nothing started');

        $scriptedSandboxWorkspacesService = new ScriptedSandboxWorkspacesService();
        $scriptedSandboxWorkspacesService->scriptedCommandRun = new SandboxCommandRun();
        $scriptedSandboxWorkspacesService->scriptedCommandRun->execAnswer = ['jobId' => 'j-4f2d', 'state' => 'running'];
        try {
            $this->runShell(['command' => 'sleep 90', 'background' => true], $scriptedSandboxWorkspacesService);
            self::fail('no refusal on the direct transport');
        } catch (BadRequestException $badRequestException) {
            self::assertStringEndsWith('Nothing was run.', $badRequestException->getMessage());
        }
        self::assertSame([], $this->sandboxShellMCPPackage->fakeAgentBackgroundJobsService->starts);
    }

    /**
     * Of the limits of the conversation only the unreported jobs free up within the turn (when one of them ends): that
     * refusal is temporary; the jobs since the owner's message and a scheduled run's jobs stay used, a plain refusal.
     */
    public function testOnlyTheLimitOfTheUnreportedJobsRefusesTemporarily(): void
    {
        $temporaryRefusal = SandboxShellMCPPackage::buildAdmissionLimitRefusal(AgentBackgroundJobAdmission::refused(AgentBackgroundJobAdmission::REFUSAL_REASON_TOO_MANY_JOBS, 'Not started: two background jobs of this conversation still run.'));
        self::assertInstanceOf(AgentToolCallRefusedTemporarilyException::class, $temporaryRefusal);
        self::assertSame('Not started: two background jobs of this conversation still run. Nothing was run.', $temporaryRefusal->getMessage());
        foreach ([AgentBackgroundJobAdmission::REFUSAL_REASON_OWNER_TURN_JOBS, AgentBackgroundJobAdmission::REFUSAL_REASON_SCHEDULE_RUN] as $refusalReason) {
            $plainRefusal = SandboxShellMCPPackage::buildAdmissionLimitRefusal(AgentBackgroundJobAdmission::refused($refusalReason, 'Not started.'));
            self::assertNotInstanceOf(AgentToolCallRefusedTemporarilyException::class, $plainRefusal, $refusalReason);
            self::assertInstanceOf(BadRequestException::class, $plainRefusal, $refusalReason);
        }
    }

    public function testTheLimitTextAndTheJobLabelArePure(): void
    {
        self::assertSame('Two commands already run in the background (#3, #4): wait for one or stop one before another long command.', SandboxShellMCPPackage::buildBackgroundLimitText(['x_1' => '#3', 'x_2' => '#4']));
        self::assertSame('npm run build', SandboxShellMCPPackage::buildJobLabel("  npm   run\n build "));
        self::assertSame(120, mb_strlen(SandboxShellMCPPackage::buildJobLabel(str_repeat('a', 300))));
    }

    /**
     * @param array<string, mixed> $arguments
     */
    protected function runShell(array $arguments, ?ScriptedSandboxWorkspacesService $scriptedSandboxWorkspacesService = null, ?AgentToolCallProvenance $agentToolCallProvenance = null): \DDD\Presentation\Mcp\Client\Sandbox\Dtos\SandboxToolResponseDto
    {
        $requestDto = new ShellRequestDto();
        foreach ($arguments as $name => $value) {
            $requestDto->$name = $value;
        }
        return $this->sandboxShellMCPPackage->shell($requestDto, $scriptedSandboxWorkspacesService ?? $this->sandboxWorkspacesService, $agentToolCallProvenance ?? new AgentToolCallProvenance());
    }

    /** A call of the root conversation the fake core files its jobs under (501). */
    protected function rootProvenance(): AgentToolCallProvenance
    {
        $agentToolCallProvenance = new AgentToolCallProvenance();
        $agentToolCallProvenance->conversationId = 501;
        return $agentToolCallProvenance;
    }

    /** A session of the workspace with one command run, no mark: @return string its sandbox id */
    protected function startSessionWithoutJobs(): string
    {
        $this->runShell(['command' => 'ls']);
        return (string)$this->sandboxWorkspacesService->findSession('space-7')->sessionId;
    }

    /** Moves the start of every mark of the workspace `$seconds` into the past */
    protected function ageMarks(int $seconds): void
    {
        foreach ($this->sandboxWorkspacesService->findDetachedExecs('space-7')->getElements() as $sandboxDetachedExec) {
            $agedMark = SandboxDetachedExec::create($sandboxDetachedExec->execId, $sandboxDetachedExec->sandboxId, $sandboxDetachedExec->shellName, $sandboxDetachedExec->conversationKey, $sandboxDetachedExec->startedAt - $seconds, $sandboxDetachedExec->deadlineAt);
            $this->sandboxWorkspacesService->rememberDetachedExec('space-7', $agedMark);
        }
    }

    /** @return string[] the reserved places of the workspace that stand */
    protected function findReservedPlaceIds(): array
    {
        $reservedPlaceIds = [];
        foreach ($this->sandboxWorkspacesService->findDetachedExecs('space-7')->getElements() as $sandboxDetachedExec) {
            if (str_starts_with($sandboxDetachedExec->execId, SandboxWorkspacesService::RESERVED_EXEC_ID_PREFIX)) {
                $reservedPlaceIds[] = $sandboxDetachedExec->execId;
            }
        }
        return $reservedPlaceIds;
    }

    /** A call of another root conversation that shares the workspace */
    protected function provenanceOfAnotherRoot(): AgentToolCallProvenance
    {
        $agentToolCallProvenance = new AgentToolCallProvenance();
        $agentToolCallProvenance->conversationId = 777;
        return $agentToolCallProvenance;
    }

    protected function readField(\DDD\Presentation\Mcp\Client\Sandbox\Dtos\SandboxToolResponseDto $responseDto, string $name): mixed
    {
        return $responseDto->fields[$name] ?? null;
    }

    /**
     * @return array<string, mixed> the body of the last exec start the sandbox service received
     */
    protected function findLastExecStartBody(): array
    {
        $execStarts = array_values(array_filter($this->sandboxWorkspacesService->fakeSandboxServiceHandler->requests, static fn(array $request): bool => $request['method'] === 'POST' && str_ends_with($request['path'], '/execs')));
        return (array)($execStarts[count($execStarts) - 1]['body'] ?? []);
    }
}
