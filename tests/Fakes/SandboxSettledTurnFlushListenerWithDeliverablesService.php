<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Services\Sandboxes\Agents\SandboxSettledTurnFlushListener;

/**
 * The settled-turn listener with the deliverables service the test sets (or none, as with a ddd-agents before 2.9).
 */
class SandboxSettledTurnFlushListenerWithDeliverablesService extends SandboxSettledTurnFlushListener
{
    public ?object $agentTurnDeliverablesService = null;

    protected function findAgentTurnDeliverablesService(): ?object
    {
        return $this->agentTurnDeliverablesService;
    }
}
