<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes\Transports;

use DDD\Domain\AI\Entities\Sandboxes\SandboxExecWindowResult;
use DDD\Domain\AI\Entities\Sandboxes\SandboxServiceContract;
use Symfony\Component\DependencyInjection\Attribute\Exclude;

/**
 * The output listener of a command followed within its window
 * ({@see SandboxServiceRunnerTransportService::followExecWithinWindow()}): keeps the end of what it printed
 * ({@see SandboxExecWindowResult::cutToOutputSoFar()}) and passes every event on to the caller's listener. One object
 * per follow; no service.
 *
 * @phpstan-consistent-constructor
 */
#[Exclude]
class SandboxExecOutputCollector
{
    /** @var string The end of stdout and stderr in arrival order */
    public string $outputSoFar = '';

    /** @var (callable(string, string): void)|null The caller's listener */
    public $outputListener = null;

    /**
     * @param (callable(string, string): void)|null $outputListener
     * @return static
     */
    public static function create(?callable $outputListener): static
    {
        $sandboxExecOutputCollector = new static();
        $sandboxExecOutputCollector->outputListener = $outputListener;
        return $sandboxExecOutputCollector;
    }

    /**
     * @param string $stream the event's stream ({@see SandboxServiceContract::EVENT_STDOUT}, EVENT_STDERR, …)
     * @param string $text
     * @return void
     */
    public function collectOutput(string $stream, string $text): void
    {
        if ($stream === SandboxServiceContract::EVENT_STDOUT || $stream === SandboxServiceContract::EVENT_STDERR) {
            $this->outputSoFar = SandboxExecWindowResult::cutToOutputSoFar($this->outputSoFar . $text);
        }
        if ($this->outputListener !== null) {
            ($this->outputListener)($stream, $text);
        }
    }

    /**
     * @return string|null what was kept; null for no output
     */
    public function findOutputSoFar(): ?string
    {
        return $this->outputSoFar !== '' ? $this->outputSoFar : null;
    }
}
