<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Trace;

use DDD\Domain\AI\Entities\Conversations\Agent\AgentToolCallProvenance;
use DDD\Domain\AI\Entities\Conversations\Messages\AIConversationMessage;
use DDD\Domain\AI\Entities\Conversations\Messages\ToolCall;
use DDD\Domain\AI\Entities\Conversations\Trace\AgentTraceOptions;
use DDD\Domain\AI\Entities\Conversations\Trace\AgentTraceStep;
use DDD\Domain\AI\Entities\Sandboxes\SandboxCommandRun;
use DDD\Domain\AI\Entities\Sandboxes\SandboxJobRead;
use DDD\Domain\AI\Entities\Sandboxes\SandboxShellResultReader;
use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceSyncResult;
use DDD\Domain\AI\Services\Sandboxes\Agents\Trace\SandboxTraceStepEnricherService;
use DDD\Presentation\Mcp\Client\Sandbox\Dtos\ShellRequestDto;
use DDD\Presentation\Mcp\Client\Sandbox\SandboxShellMCPPackage;
use DDD\Tests\AgentSandbox\Fakes\SandboxShellMCPPackageWithoutWorkspaceClaim;
use DDD\Tests\AgentSandbox\Fakes\ScriptedSandboxWorkspacesService;
use PHPUnit\Framework\TestCase;

/**
 * Writer and reader of the shell tool's answer, pinned together: every answer read here is built by the tool's own
 * code ({@see SandboxShellMCPPackage::shell()}) over a scripted runner answer, then taken apart by
 * {@see SandboxShellResultReader}. A change of the tool's wording that the reader does not follow fails here.
 */
class SandboxShellResultReaderTest extends TestCase
{
    public function testACommandIsReadWithItsExitCodeDurationFolderAndBothOutputs(): void
    {
        $answer = $this->runCommand([
            'exitCode' => 2,
            'durationMs' => 1234,
            'cwd' => '/workspace/work/c12',
            'stdout' => ['head' => "building\nlinking\n", 'tail' => ''],
            'stderr' => ['head' => "ld: symbol not found\n", 'tail' => ''],
        ]);

        $reader = SandboxShellResultReader::read($answer);

        self::assertSame(SandboxShellResultReader::KIND_COMMAND, $reader->kind);
        self::assertSame(2, $reader->exitCode);
        self::assertSame(1200, $reader->durationMs, 'the answer names the duration with one decimal of a second');
        self::assertSame('/workspace/work/c12', $reader->cwd);
        self::assertFalse($reader->timedOut);
        self::assertFalse($reader->shellRestarted);
        self::assertSame("building\nlinking", $reader->output);
        self::assertSame('ld: symbol not found', $reader->errorOutput);
        self::assertFalse($reader->isTruncated);
        self::assertSame([], $reader->noteLines);
    }

    public function testATimeoutANewShellAndAMissingExitCodeAreRead(): void
    {
        $answer = $this->runCommand([
            'exitCode' => null,
            'durationMs' => 60000,
            'cwd' => '/workspace',
            'timedOut' => true,
            'shellRestarted' => true,
            'stdout' => ['head' => "step 1\n", 'tail' => ''],
        ]);

        $reader = SandboxShellResultReader::read($answer);

        self::assertNull($reader->exitCode);
        self::assertSame(60000, $reader->durationMs);
        self::assertSame('/workspace', $reader->cwd);
        self::assertTrue($reader->timedOut);
        self::assertTrue($reader->shellRestarted);
        self::assertSame('step 1', $reader->output);
    }

    public function testACutOutputIsMarkedAndTheChangedFilesAreNoOutput(): void
    {
        $syncResult = new SandboxWorkspaceSyncResult();
        $syncResult->addChange('out/report.csv', SandboxWorkspaceSyncResult::CHANGE_NEW, 2048);
        $answer = $this->runCommand([
            'exitCode' => 0,
            'durationMs' => 300,
            'cwd' => '/workspace',
            'spillPath' => '/workspace/.runner/out-3.log',
            'stdout' => ['head' => "row 1\nrow 2\n", 'tail' => "row 999\n", 'truncated' => true, 'bytes' => 90000],
        ], $syncResult);

        $reader = SandboxShellResultReader::read($answer);

        self::assertTrue($reader->isTruncated);
        self::assertStringStartsWith("row 1\nrow 2\n…[", $reader->output);
        self::assertStringEndsWith("]…\nrow 999", $reader->output);
        self::assertCount(1, $reader->noteLines);
        self::assertStringStartsWith(SandboxShellResultReader::CHANGED_FILES_LINE_PREFIX . 'out/report.csv', $reader->noteLines[0]);
        self::assertStringNotContainsString('out/report.csv', $reader->output);
    }

    public function testNoOutputReadsAsEmptyAndTheNotesOfTheFirstAnswerAreSetAside(): void
    {
        $workspacesService = new ScriptedSandboxWorkspacesService();
        $workspacesService->scriptedStateNote = "3 files in the workspace\nNOTES.md · 1 KB";
        $workspacesService->scriptedSessionRestart = true;
        $answer = $this->runCommand(['exitCode' => 0, 'durationMs' => 40, 'cwd' => '/workspace'], null, $workspacesService);

        self::assertStringStartsWith(SandboxShellResultReader::STATE_NOTE_FIRST_LINE . "\n", $answer, 'the tool put its workspace note in front');
        self::assertStringContainsString("\n" . SandboxShellResultReader::STATE_NOTE_LAST_LINE . "\nexit 0", $answer);
        $reader = SandboxShellResultReader::read($answer);

        self::assertSame(SandboxShellResultReader::KIND_COMMAND, $reader->kind);
        self::assertSame(0, $reader->exitCode);
        self::assertSame('', $reader->output);
        self::assertSame('', $reader->errorOutput);
        self::assertSame([SandboxShellMCPPackage::SESSION_RESTARTED_LINE], $reader->noteLines);
        self::assertSame(SandboxShellMCPPackage::SESSION_RESTARTED_LINE, SandboxShellResultReader::SESSION_RESTARTED_LINE);
    }

    public function testAStartedBackgroundJobAndAJobThatWasAskedForAreRead(): void
    {
        $workspacesService = new ScriptedSandboxWorkspacesService();
        $workspacesService->scriptedCommandRun = new SandboxCommandRun();
        $workspacesService->scriptedCommandRun->execAnswer = ['jobId' => 'j-4f2a', 'state' => 'running'];
        $startRequest = new ShellRequestDto();
        $startRequest->command = 'python3 train.py';
        $startRequest->background = true;
        $started = SandboxShellResultReader::read($this->shell($startRequest, $workspacesService));

        self::assertSame(SandboxShellResultReader::KIND_JOB_STARTED, $started->kind);
        self::assertSame('j-4f2a', $started->jobId);
        self::assertNull($started->exitCode);

        $workspacesService->scriptedJobRead = new SandboxJobRead();
        $workspacesService->scriptedJobRead->jobAnswer = ['state' => 'running', 'durationMs' => 5300, 'stdout' => ['head' => "epoch 1\n", 'tail' => '']];
        $readRequest = new ShellRequestDto();
        $readRequest->jobId = 'j-4f2a';
        $running = SandboxShellResultReader::read($this->shell($readRequest, $workspacesService));

        self::assertSame(SandboxShellResultReader::KIND_JOB_READ, $running->kind);
        self::assertSame('j-4f2a', $running->jobId);
        self::assertSame('running', $running->jobState);
        self::assertNull($running->exitCode);
        self::assertSame(5300, $running->durationMs);
        self::assertSame('epoch 1', $running->output);
        self::assertSame([SandboxShellResultReader::JOB_STILL_RUNNING_LINE], $running->noteLines);

        $workspacesService->scriptedJobRead->jobAnswer = ['state' => 'finished', 'exitCode' => 1, 'durationMs' => 9000, 'stderr' => ['head' => "Traceback\n", 'tail' => '']];
        $finished = SandboxShellResultReader::read($this->shell($readRequest, $workspacesService));

        self::assertSame('finished', $finished->jobState);
        self::assertSame(1, $finished->exitCode);
        self::assertSame('', $finished->output);
        self::assertSame('Traceback', $finished->errorOutput);
    }

    public function testAnAnswerThatIsNoStatusLineIsLeftUnread(): void
    {
        $reader = SandboxShellResultReader::read('Nothing run: command is missing. Pass the bash command, or jobId for a background job.');

        self::assertNull($reader->kind);
        self::assertSame('', $reader->output);
    }

    public function testTheEnricherBuildsTheTerminalBlockAndKeepsTheOutputForTheDebugLevel(): void
    {
        $answer = $this->runCommand([
            'exitCode' => 0,
            'durationMs' => 800,
            'cwd' => '/workspace/work/c12',
            'stdout' => ['head' => "token api_key=sk-live-0123456789abcdefghij ok\n", 'tail' => ''],
        ]);
        $toolCall = new ToolCall();
        $toolCall->name = 'shell';
        $toolCall->arguments = ['command' => 'curl -H "Authorization: Bearer sk-live-0123456789abcdefghij" https://example.org'];
        $toolCall->result = (string)json_encode(['content' => [['type' => 'text', 'text' => $answer]], 'isError' => false]);
        $toolCallMessage = new AIConversationMessage();
        $toolCallMessage->messageType = AIConversationMessage::MESSAGE_TOOL_CALL;
        $toolCallMessage->toolCall = $toolCall;
        $enricher = new class extends SandboxTraceStepEnricherService {
            public function __construct()
            {
            }
        };

        $stepsLevelStep = AgentTraceStep::ofKind(AgentTraceStep::KIND_TOOL_CALL);
        $stepsLevelStep->toolName = 'shell';
        $enricher->enrichTraceStep($stepsLevelStep, $toolCallMessage, AgentTraceOptions::of(AgentTraceOptions::DETAIL_LEVEL_STEPS));

        self::assertSame(AgentTraceStep::DETAIL_TERMINAL, $stepsLevelStep->detailKind);
        self::assertStringStartsWith('curl -H "Authorization: Bearer ', $stepsLevelStep->terminal->command);
        self::assertStringNotContainsString('sk-live-0123456789abcdefghij', $stepsLevelStep->terminal->command);
        self::assertSame(0, $stepsLevelStep->terminal->exitCode);
        self::assertSame(800, $stepsLevelStep->terminal->durationMs);
        self::assertSame('/workspace/work/c12', $stepsLevelStep->terminal->cwd);
        self::assertFalse($stepsLevelStep->terminal->isBackground);
        self::assertNull($stepsLevelStep->terminal->output, 'the output is no part of the STEPS level');

        $debugLevelStep = AgentTraceStep::ofKind(AgentTraceStep::KIND_TOOL_CALL);
        $debugLevelStep->toolName = 'shell';
        $enricher->enrichTraceStep($debugLevelStep, $toolCallMessage, AgentTraceOptions::of(AgentTraceOptions::DETAIL_LEVEL_DEBUG));

        self::assertStringEndsWith(' ok', $debugLevelStep->terminal->output);
        self::assertStringNotContainsString('sk-live-0123456789abcdefghij', $debugLevelStep->terminal->output);
        self::assertNull($debugLevelStep->terminal->errorOutput);

        $fileEditStep = AgentTraceStep::ofKind(AgentTraceStep::KIND_TOOL_CALL);
        $fileEditStep->toolName = 'editFile';
        $enricher->enrichTraceStep($fileEditStep, $toolCallMessage, AgentTraceOptions::of());
        self::assertSame(AgentTraceStep::DETAIL_FILE_EDIT, $fileEditStep->detailKind);
        self::assertNull($fileEditStep->terminal);

        $foreignStep = AgentTraceStep::ofKind(AgentTraceStep::KIND_TOOL_CALL);
        $foreignStep->toolName = 'searchServiceAreas';
        $enricher->enrichTraceStep($foreignStep, $toolCallMessage, AgentTraceOptions::of());
        self::assertNull($foreignStep->detailKind, 'a step of another package is left as it is');
    }

    /**
     * The answer the shell tool writes for a foreground command with the given runner answer.
     *
     * @param array<string, mixed> $execAnswer
     */
    protected function runCommand(array $execAnswer, ?SandboxWorkspaceSyncResult $syncResult = null, ?ScriptedSandboxWorkspacesService $workspacesService = null): string
    {
        $workspacesService ??= new ScriptedSandboxWorkspacesService();
        $workspacesService->scriptedCommandRun = new SandboxCommandRun();
        $workspacesService->scriptedCommandRun->execAnswer = $execAnswer;
        $workspacesService->scriptedCommandRun->syncResult = $syncResult;
        $requestDto = new ShellRequestDto();
        $requestDto->command = 'make all';
        return $this->shell($requestDto, $workspacesService);
    }

    protected function shell(ShellRequestDto $requestDto, ScriptedSandboxWorkspacesService $workspacesService): string
    {
        return (new SandboxShellMCPPackageWithoutWorkspaceClaim())->shell($requestDto, $workspacesService, new AgentToolCallProvenance())->toLlmMarkdown();
    }
}
