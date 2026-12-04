<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

/**
 * What a foreground command did within its window
 * ({@see \DDD\Domain\AI\Services\Sandboxes\SandboxDetachableExecTransport::executeWithinWindow()}): it ended (the exec
 * result), it paused for the host (the `DRIVE_REQUESTS` answer), or it still runs when the window is over (no answer;
 * the exec is left untouched and may be detached). The window never ends a command and never reports `NO_ANSWER`.
 */
class SandboxExecWindowResult
{
    /** @var string The `status` of the answer the window loop of a paused command hands back while the command still runs */
    public const string STATUS_STILL_RUNNING = 'STILL_RUNNING';

    /** @var int The most characters of {@see $outputSoFar} (the end of the output: the latest lines) */
    public const int OUTPUT_SO_FAR_MAX_CHARACTERS = 2000;

    public string $execId = '';

    /** @var bool Whether the command ended within the window ({@see $execAnswer} is its result) */
    public bool $hasEnded = false;

    /** @var array<string, mixed>|null The exec result, or the `DRIVE_REQUESTS` answer of a pause; null while it runs */
    public ?array $execAnswer = null;

    /** @var string|null The end of what the command printed within the window (stdout and stderr in arrival order) */
    public ?string $outputSoFar = null;

    /** @var float Seconds of the window that were left when the answer came (0 when the window ran out) */
    public float $secondsLeftInWindow = 0.0;

    /**
     * @param string $execId
     * @param array<string, mixed> $execResult
     * @param string|null $outputSoFar
     * @param float $secondsLeftInWindow
     * @return static the command ended within the window
     */
    public static function ended(string $execId, array $execResult, ?string $outputSoFar, float $secondsLeftInWindow): static
    {
        $sandboxExecWindowResult = new static();
        $sandboxExecWindowResult->execId = $execId;
        $sandboxExecWindowResult->hasEnded = true;
        $sandboxExecWindowResult->execAnswer = $execResult;
        $sandboxExecWindowResult->outputSoFar = $outputSoFar;
        $sandboxExecWindowResult->secondsLeftInWindow = max(0.0, $secondsLeftInWindow);
        return $sandboxExecWindowResult;
    }

    /**
     * @param string $execId
     * @param array<string, mixed> $driveRequestsAnswer
     * @param string|null $outputSoFar
     * @param float $secondsLeftInWindow
     * @return static the command paused for the host within the window
     */
    public static function paused(string $execId, array $driveRequestsAnswer, ?string $outputSoFar, float $secondsLeftInWindow): static
    {
        $sandboxExecWindowResult = new static();
        $sandboxExecWindowResult->execId = $execId;
        $sandboxExecWindowResult->execAnswer = $driveRequestsAnswer;
        $sandboxExecWindowResult->outputSoFar = $outputSoFar;
        $sandboxExecWindowResult->secondsLeftInWindow = max(0.0, $secondsLeftInWindow);
        return $sandboxExecWindowResult;
    }

    /**
     * @param string $execId
     * @param string|null $outputSoFar
     * @return static the command still runs when the window is over
     */
    public static function stillRunning(string $execId, ?string $outputSoFar): static
    {
        $sandboxExecWindowResult = new static();
        $sandboxExecWindowResult->execId = $execId;
        $sandboxExecWindowResult->outputSoFar = $outputSoFar;
        return $sandboxExecWindowResult;
    }

    /**
     * @return bool whether the command waits for the host (a `drive` verb of the in-session CLI)
     */
    public function isPaused(): bool
    {
        return !$this->hasEnded && ($this->execAnswer['status'] ?? null) === 'DRIVE_REQUESTS';
    }

    /**
     * @return bool whether the command still runs after the window
     */
    public function isStillRunning(): bool
    {
        return !$this->hasEnded && $this->execAnswer === null;
    }

    /**
     * The answer a loop over paused commands goes on with: the result, the next pause, or a still-running mark.
     *
     * @return array<string, mixed>
     */
    public function toLoopAnswer(): array
    {
        return $this->execAnswer ?? ['status' => static::STATUS_STILL_RUNNING, 'execId' => $this->execId];
    }

    /**
     * Pure: the end of an output, at most {@see OUTPUT_SO_FAR_MAX_CHARACTERS} characters.
     *
     * @param string $output
     * @return string
     */
    public static function cutToOutputSoFar(string $output): string
    {
        return mb_strlen($output) > static::OUTPUT_SO_FAR_MAX_CHARACTERS ? mb_substr($output, -static::OUTPUT_SO_FAR_MAX_CHARACTERS) : $output;
    }
}
