<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Integration\Support;

use DDD\Tests\Agents\Support\PackageKernelDirectories;

/**
 * The cache and log directories of {@see SandboxDatabaseTestKernel} below the system temp directory, keyed by this
 * package's directory and fingerprinted over the sources of this package AND of ddd-agents (a change of either
 * rebuilds the container).
 */
class SandboxKernelDirectories extends PackageKernelDirectories
{
    public function __construct(string $packageDirectory, protected string $agentsPackageDirectory)
    {
        parent::__construct($packageDirectory);
    }

    /** @return string[] */
    protected function getWatchedDirectories(): array
    {
        return [
            $this->packageDirectory . '/src',
            $this->packageDirectory . '/config',
            $this->agentsPackageDirectory . '/tests/Support/kernel',
            $this->agentsPackageDirectory . '/src',
            $this->agentsPackageDirectory . '/config',
        ];
    }
}
