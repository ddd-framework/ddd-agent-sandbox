<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Integration\Support;

use DDD\Modules\AgentSandbox\AgentSandboxModule;
use DDD\Tests\Agents\Support\AgentsTestKernel;

/**
 * The kernel of the sandbox module's database tests: the package kernel of ddd-agents (framework, ddd-argus,
 * ddd-common-money, ddd-ai, ddd-agents; project directory `tests/Support/kernel` of ddd-agents) with this module after
 * it, so the provider of the sandbox runs on the background jobs of ddd-agents.
 */
class SandboxDatabaseTestKernel extends AgentsTestKernel
{
    /** @return string[] */
    public function getAdditionalModuleClasses(): array
    {
        return [...parent::getAdditionalModuleClasses(), AgentSandboxModule::class];
    }
}
