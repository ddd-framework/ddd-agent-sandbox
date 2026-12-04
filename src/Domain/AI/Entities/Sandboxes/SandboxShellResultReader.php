<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

/**
 * Reads the stored answer of the `shell` tool back into its parts: the status line, the output, the error output and
 * what a background job answered. The answer is text the tool wrote for the model
 * ({@see \DDD\Presentation\Mcp\Client\Sandbox\SandboxShellMCPPackage::shell()}); this class is the ONE place that knows
 * how to take it apart, and a test feeds it the answers the tool builds, so a change of the tool's wording fails there.
 *
 * What it reads:
 * - an optional note about the workspace in front of the first answer of a conversation, between two marker lines;
 * - the status line of a command (`exit 0 · 1.2 s · cwd /workspace`, with ` · TIMED OUT after N s: …` and
 *   ` · a new shell started (…)` when they apply), of a started background job (`started background job <id> …`) or
 *   of a job that was asked for (`job <id> · <state> · exit N · 1.2 s`), or of a command that runs on in the background
 *   as a job of the conversation (`still running after 30 s · job #12 · cwd …`, `started in the background · job #12 · cwd …`:
 *   the output so far, then the tool's lines from `Still running in the background as job #12` on);
 * - the output: what was printed, the line `stderr:` in front of the error output, `(no output)` for none, and a line
 *   `…[N bytes left out; …]…` where a long output was cut;
 * - what follows the output is no output: the line of the changed files (`changed: …`) and the lines after it.
 *
 * A command that prints a line `stderr:` or a line starting with `changed: ` itself is read as if the tool had written
 * it: the answer does not tell the two apart.
 */
class SandboxShellResultReader
{
    /** @var string The first line of the workspace note in front of an answer */
    public const string STATE_NOTE_FIRST_LINE = '[workspace state at the start of this conversation]';

    /** @var string The last line of the workspace note in front of an answer */
    public const string STATE_NOTE_LAST_LINE = '[end of workspace state; the answer of this call follows]';

    /** @var string The line in front of the error output */
    public const string ERROR_OUTPUT_LABEL_LINE = 'stderr:';

    /** @var string The line of a command that printed nothing */
    public const string NO_OUTPUT_LINE = '(no output)';

    /** @var string The start of the line that names the changed files */
    public const string CHANGED_FILES_LINE_PREFIX = 'changed: ';

    /** @var string The line after the output of a background job that still runs */
    public const string JOB_STILL_RUNNING_LINE = 'Still running: ask again later with the same jobId.';

    /** @var string The line after the output of a call that restarted the shell session */
    public const string SESSION_RESTARTED_LINE = 'Session restarted, shell state reset: the files are back from the last save; the shell is back in this conversation\'s work/ folder and background jobs of before are gone.';

    /** @var string The start of the first line after the output of a command that runs on in the background */
    public const string DETACHED_ANSWER_LINE_PREFIX = 'Still running in the background as job #';

    /** @var string The output line of a command that runs on in the background and printed nothing yet */
    public const string NO_OUTPUT_YET_LINE = '(no output yet)';

    /** @var string[] The tool's own lines after the output of an answer that names no changed files */
    public const array CLOSING_LINES = [self::JOB_STILL_RUNNING_LINE, self::SESSION_RESTARTED_LINE];

    /** @var string The kind of an answer of a command that ran in the foreground */
    public const string KIND_COMMAND = 'COMMAND';

    /** @var string The kind of the answer that a background job was started */
    public const string KIND_JOB_STARTED = 'JOB_STARTED';

    /** @var string The kind of the answer of a background job that was asked for */
    public const string KIND_JOB_READ = 'JOB_READ';

    /** @var string The kind of the answer of a command that runs on in the background as a job of the conversation */
    public const string KIND_JOB_DETACHED = 'JOB_DETACHED';

    /** @var string|null One of the KIND_* constants; null for an answer this reader does not know (an error text) */
    public ?string $kind = null;

    /** @var int|null The exit code; null when the shell reported none or the job still runs */
    public ?int $exitCode = null;

    /** @var int|null How long the command or the job ran */
    public ?int $durationMs = null;

    /** @var string|null The working directory after the command */
    public ?string $cwd = null;

    /** @var bool Whether the command was killed at its time limit */
    public bool $timedOut = false;

    /** @var bool Whether the command ran in a new shell */
    public bool $shellRestarted = false;

    /** @var string|null The id of the background job */
    public ?string $jobId = null;

    /** @var string|null The state of the background job that was asked for (`running`, `finished`, …) */
    public ?string $jobState = null;

    /** @var string The output as the answer holds it (head and tail when it was long); '' for none */
    public string $output = '';

    /** @var string The error output as the answer holds it; '' for none */
    public string $errorOutput = '';

    /** @var bool Whether the answer leaves a part of the output out */
    public bool $isTruncated = false;

    /** @var string[] The lines after the output: the changed files and the notes of the workspace */
    public array $noteLines = [];

    /**
     * Reads the text of a stored answer of the `shell` tool.
     *
     * @param string $resultText the text content of the stored result
     * @return static
     */
    public static function read(string $resultText): static
    {
        $reader = new static();
        $lines = explode("\n", $resultText);
        // the workspace note in front of the first answer of a conversation
        if (($lines[0] ?? '') === static::STATE_NOTE_FIRST_LINE) {
            $noteEndPosition = array_search(static::STATE_NOTE_LAST_LINE, $lines, true);
            if ($noteEndPosition !== false) {
                $lines = array_slice($lines, (int)$noteEndPosition + 1);
            }
        }
        $statusLine = (string)array_shift($lines);
        if (!$reader->readStatusLine($statusLine)) {
            return $reader;
        }
        if ($reader->kind === static::KIND_JOB_STARTED) {
            $reader->noteLines = array_values($lines);
            return $reader;
        }
        if ($reader->kind === static::KIND_JOB_DETACHED) {
            $outputLines = [];
            while ($lines !== [] && !str_starts_with((string)$lines[array_key_first($lines)], static::DETACHED_ANSWER_LINE_PREFIX)) {
                $outputLines[] = (string)array_shift($lines);
            }
            $reader->noteLines = array_values($lines);
            $reader->output = $outputLines === [static::NO_OUTPUT_YET_LINE] ? '' : implode("\n", $outputLines);
            return $reader;
        }
        // what follows the line of the changed files is no output; without such a line everything is output
        $changedFilesLinePosition = null;
        foreach ($lines as $linePosition => $line) {
            if (str_starts_with($line, static::CHANGED_FILES_LINE_PREFIX)) {
                $changedFilesLinePosition = $linePosition;
            }
        }
        if ($changedFilesLinePosition !== null) {
            $reader->noteLines = array_values(array_slice($lines, $changedFilesLinePosition));
            $lines = array_slice($lines, 0, $changedFilesLinePosition);
        }
        // without a line of changed files the tool's own closing lines still follow the output
        while ($changedFilesLinePosition === null && $lines !== [] && in_array($lines[array_key_last($lines)], static::CLOSING_LINES, true)) {
            array_unshift($reader->noteLines, (string)array_pop($lines));
        }
        $errorOutputLabelPosition = array_search(static::ERROR_OUTPUT_LABEL_LINE, $lines, true);
        $outputLines = $errorOutputLabelPosition === false ? $lines : array_slice($lines, 0, (int)$errorOutputLabelPosition);
        $errorOutputLines = $errorOutputLabelPosition === false ? [] : array_slice($lines, (int)$errorOutputLabelPosition + 1);
        if ($errorOutputLabelPosition === false && ($outputLines[0] ?? null) === static::NO_OUTPUT_LINE) {
            // `(no output)` is followed by the notes of the workspace when no file changed
            $reader->noteLines = [...array_slice($outputLines, 1), ...$reader->noteLines];
            $outputLines = [];
        }
        foreach ([...$outputLines, ...$errorOutputLines] as $line) {
            if (preg_match('/^…\[\d+ bytes left out; /u', $line) === 1) {
                $reader->isTruncated = true;
                break;
            }
        }
        $reader->output = implode("\n", $outputLines);
        $reader->errorOutput = implode("\n", $errorOutputLines);
        return $reader;
    }

    /**
     * Reads the first line of an answer; false for a line that is no status line of the tool.
     *
     * @param string $statusLine
     * @return bool
     */
    protected function readStatusLine(string $statusLine): bool
    {
        if (preg_match('/^exit (\?|-?\d+) · (\d+(?:\.\d+)?) s · cwd (.*)$/u', $statusLine, $commandParts) === 1) {
            $this->kind = static::KIND_COMMAND;
            $this->exitCode = $commandParts[1] === '?' ? null : (int)$commandParts[1];
            $this->durationMs = (int)round((float)$commandParts[2] * 1000);
            $remainder = $commandParts[3];
            $shellRestartedPosition = strpos($remainder, ' · a new shell started');
            if ($shellRestartedPosition !== false) {
                $this->shellRestarted = true;
                $remainder = substr($remainder, 0, $shellRestartedPosition);
            }
            $timedOutPosition = strpos($remainder, ' · TIMED OUT after ');
            if ($timedOutPosition !== false) {
                $this->timedOut = true;
                $remainder = substr($remainder, 0, $timedOutPosition);
            }
            $this->cwd = $remainder;
            return true;
        }
        if (preg_match('/^(?:still running after (\d+) s|started in the background) · job (#\d+) · cwd (.*)$/u', $statusLine, $detachedParts) === 1) {
            $this->kind = static::KIND_JOB_DETACHED;
            $this->jobId = $detachedParts[2];
            $this->jobState = 'running';
            $this->durationMs = $detachedParts[1] !== '' ? (int)$detachedParts[1] * 1000 : null;
            $this->cwd = $detachedParts[3];
            return true;
        }
        if (preg_match('/^started background job (\S+) \(killed after \d+ s\)\./u', $statusLine, $jobStartParts) === 1) {
            $this->kind = static::KIND_JOB_STARTED;
            $this->jobId = $jobStartParts[1];
            return true;
        }
        if (preg_match('/^job (\S+) · ([A-Za-z]+)(?: · exit (-?\d+))? · (\d+(?:\.\d+)?) s$/u', $statusLine, $jobReadParts) === 1) {
            $this->kind = static::KIND_JOB_READ;
            $this->jobId = $jobReadParts[1];
            $this->jobState = $jobReadParts[2];
            $this->exitCode = ($jobReadParts[3] ?? '') !== '' ? (int)$jobReadParts[3] : null;
            $this->durationMs = (int)round((float)$jobReadParts[4] * 1000);
            return true;
        }
        return false;
    }
}
