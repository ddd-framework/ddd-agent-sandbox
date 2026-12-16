<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Services\Sandboxes\SandboxRunnerClientService;
use DDD\Symfony\Commands\Sandbox\SandboxCheckRunner;
use Symfony\Component\Console\Style\SymfonyStyle;

/** The deploy check on a fake runner client, without the project's image.yaml */
class HealthAnsweringSandboxCheckRunner extends SandboxCheckRunner
{
    public function __construct(protected SandboxRunnerClientService $fakeSandboxRunnerClientService)
    {
        parent::__construct();
    }

    protected function getSandboxRunnerClientService(): SandboxRunnerClientService
    {
        return $this->fakeSandboxRunnerClientService;
    }

    protected function findExpectedImageConfigHash(SymfonyStyle $symfonyStyle): ?string
    {
        return '';
    }
}
