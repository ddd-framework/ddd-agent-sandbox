<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes\Agents\Trace;

use DDD\Domain\AI\Entities\Conversations\Messages\AIConversationMessage;
use DDD\Domain\AI\Entities\Conversations\Messages\RequestSnapshot;
use DDD\Domain\AI\Entities\Conversations\Trace\AgentTraceOptions;
use DDD\Domain\AI\Entities\Conversations\Trace\AgentTraceStep;
use DDD\Domain\AI\Entities\Conversations\Trace\AgentTraceTerminal;
use DDD\Domain\AI\Entities\Sandboxes\SandboxShellResultReader;
use DDD\Domain\AI\Services\Conversations\Trace\AgentTraceStepEnricher;
use DDD\Infrastructure\Services\Service;

/**
 * Adds what the sandbox knows to the trace steps of its tools: the terminal block of a `shell` call (the command from
 * the stored arguments; exit code, duration, working directory and output from the stored answer, read by
 * {@see SandboxShellResultReader}) and the mark of a file edit on `writeWorkspaceFile` and `editWorkspaceFile` (the changed files
 * themselves are attached by the trace from the recorded file changes).
 *
 * The command is part of the terminal block at every level; the output and the error output at the DEBUG level only.
 * Both pass the secret shortener. No query: everything is read from the stored call.
 */
class SandboxTraceStepEnricherService extends Service implements AgentTraceStepEnricher
{
    /** @var string The tool that runs a command */
    public const string SHELL_TOOL_NAME = 'shell';

    /** @var string[] The tools that write or edit one file */
    /** @var string[] Today's names and the old ones (stored trace rows keep them) */
    public const array FILE_EDIT_TOOL_NAMES = ['writeWorkspaceFile', 'editWorkspaceFile', 'writeFile', 'editFile'];

    /** @var int Characters of a command in a terminal block */
    public const int COMMAND_MAX_CHARS = 4000;

    public function enrichTraceStep(AgentTraceStep $agentTraceStep, AIConversationMessage $toolCallMessage, AgentTraceOptions $agentTraceOptions): void
    {
        $toolName = (string)($agentTraceStep->toolName ?? '');
        if (in_array($toolName, static::FILE_EDIT_TOOL_NAMES, true)) {
            $agentTraceStep->detailKind = AgentTraceStep::DETAIL_FILE_EDIT;
            return;
        }
        if ($toolName !== static::SHELL_TOOL_NAME || !isset($toolCallMessage->toolCall)) {
            return;
        }
        $agentTraceStep->detailKind = AgentTraceStep::DETAIL_TERMINAL;
        $agentTraceStep->terminal = $this->buildTerminal($toolCallMessage, $agentTraceOptions);
    }

    /**
     * The terminal block of a stored `shell` call.
     *
     * @param AIConversationMessage $toolCallMessage
     * @param AgentTraceOptions $agentTraceOptions
     * @return AgentTraceTerminal
     */
    public function buildTerminal(AIConversationMessage $toolCallMessage, AgentTraceOptions $agentTraceOptions): AgentTraceTerminal
    {
        $toolCall = $toolCallMessage->toolCall;
        $arguments = is_array($toolCall->arguments ?? null) ? $toolCall->arguments : [];
        $agentTraceTerminal = new AgentTraceTerminal();
        $command = is_string($arguments['command'] ?? null) ? RequestSnapshot::shortenSecretsInText($arguments['command']) : null;
        $agentTraceTerminal->command = $command !== null && mb_strlen($command) > static::COMMAND_MAX_CHARS ? mb_substr($command, 0, static::COMMAND_MAX_CHARS) : $command;
        $argumentJobId = is_string($arguments['jobId'] ?? null) && trim($arguments['jobId']) !== '' ? trim($arguments['jobId']) : null;
        $agentTraceTerminal->isBackground = ($arguments['background'] ?? false) === true || $argumentJobId !== null;
        $agentTraceTerminal->jobId = $argumentJobId;

        $decodedResult = $toolCall->getDecodedResult();
        if ($decodedResult->isError) {
            // a refused or failed call wrote an error text, no status line: the step's status says it
            if ($agentTraceOptions->isDebug()) {
                $agentTraceTerminal->errorOutput = $this->cutOutput(RequestSnapshot::shortenSecretsInText($decodedResult->contentText));
            }
            return $agentTraceTerminal;
        }
        $sandboxShellResultReader = SandboxShellResultReader::read($decodedResult->contentText);
        if ($sandboxShellResultReader->kind === null) {
            return $agentTraceTerminal;
        }
        $agentTraceTerminal->exitCode = $sandboxShellResultReader->exitCode;
        $agentTraceTerminal->durationMs = $sandboxShellResultReader->durationMs;
        $agentTraceTerminal->cwd = $sandboxShellResultReader->cwd;
        $agentTraceTerminal->timedOut = $sandboxShellResultReader->timedOut;
        $agentTraceTerminal->isTruncated = $sandboxShellResultReader->isTruncated;
        $agentTraceTerminal->jobId = $sandboxShellResultReader->jobId ?? $agentTraceTerminal->jobId;
        $agentTraceTerminal->jobState = $sandboxShellResultReader->jobState;
        $agentTraceTerminal->isBackground = $agentTraceTerminal->isBackground || $sandboxShellResultReader->kind !== SandboxShellResultReader::KIND_COMMAND;
        if ($agentTraceOptions->isDebug()) {
            $agentTraceTerminal->output = $this->cutOutput(RequestSnapshot::shortenSecretsInText($sandboxShellResultReader->output));
            $agentTraceTerminal->errorOutput = $sandboxShellResultReader->errorOutput !== ''
                ? $this->cutOutput(RequestSnapshot::shortenSecretsInText($sandboxShellResultReader->errorOutput))
                : null;
        }
        return $agentTraceTerminal;
    }

    /**
     * @param string $output
     * @return string the output, at most as long as a result of the trace
     */
    protected function cutOutput(string $output): string
    {
        return mb_strlen($output) > AgentTraceStep::RESULT_MAX_CHARS ? mb_substr($output, 0, AgentTraceStep::RESULT_MAX_CHARS) : $output;
    }
}
