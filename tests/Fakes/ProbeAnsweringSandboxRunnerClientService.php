<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerContract;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHealth;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHandle;
use DDD\Symfony\Commands\Sandbox\SandboxCheckRunner;

/**
 * The fake runner for the deploy check: `/healthz` answers ready with a given contract, the isolation probes are refused
 * (exit 1) unless listed as reached (exit 0).
 */
class ProbeAnsweringSandboxRunnerClientService extends FakeSandboxRunnerClientService
{
    /** @var string The contract version `/healthz` answers */
    public string $healthContractVersion = SandboxRunnerContract::CONTRACT_VERSION;

    /** @var string[] probe commands that reach what they probe (exit 0) */
    public array $reachedProbeCommands = [];

    public function readHealth(string $runnerAddress): SandboxRunnerHealth
    {
        return SandboxRunnerHealth::fromArray(['status' => 'ok', 'state' => 'idle', 'contractVersion' => $this->healthContractVersion], $runnerAddress, 200);
    }

    public function execute(SandboxRunnerHandle $runnerHandle, string $command, string $shellName, ?string $cwd, int $timeoutSeconds, bool $background, ?callable $outputListener = null): array
    {
        $execAnswer = parent::execute($runnerHandle, $command, $shellName, $cwd, $timeoutSeconds, $background, $outputListener);
        if (in_array($command, SandboxCheckRunner::ISOLATION_PROBES, true) && !in_array($command, $this->reachedProbeCommands, true)) {
            $execAnswer['exitCode'] = 1;
        }
        return $execAnswer;
    }
}
