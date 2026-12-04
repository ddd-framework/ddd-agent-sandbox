<?php

declare(strict_types=1);

/**
 * Bootstrap of the database suite (`integration`), required by tests/bootstrap.php when
 * DDD_AGENTS_TEST_DRIVER=pdo_mysql|pdo_pgsql is set. The suite runs on the test support of ddd-agents: its throwaway
 * databases (`vendor/mgamadeus/ddd-agents/tests/Integration/docker-compose.yml`), its environment, its database base
 * class; the kernel is ddd-agents' package kernel plus this module ({@see SandboxDatabaseTestKernel}). A run of its
 * own: the unit suite needs the minimal container of tests/bootstrap.php and runs without the variable.
 *
 * @var Composer\Autoload\ClassLoader $classLoader the loader tests/bootstrap.php set up
 */

use DDD\Tests\Agents\Support\PackageTestEnvironment;
use DDD\Tests\Agents\Support\TestContainerRegistry;
use DDD\Tests\AgentSandbox\Integration\Support\SandboxDatabaseTestKernel;
use DDD\Tests\AgentSandbox\Integration\Support\SandboxKernelDirectories;

$packageDirectory = dirname(__DIR__, 2);
// ddd-agents beside this package in a host's vendor/, or in the package's own vendor/
$agentsPackageDirectory = is_dir($packageDirectory . '/vendor/mgamadeus/ddd-agents')
    ? $packageDirectory . '/vendor/mgamadeus/ddd-agents'
    : dirname($packageDirectory) . '/ddd-agents';
if (!is_file($agentsPackageDirectory . '/tests/Support/DatabaseTestCase.php')) {
    throw new RuntimeException('The database suite needs the test support of mgamadeus/ddd-agents (tests/Support) at ' . $agentsPackageDirectory);
}
$classLoader->addPsr4('DDD\\Tests\\Agents\\', $agentsPackageDirectory . '/tests/');

(new PackageTestEnvironment($agentsPackageDirectory))->apply();
(new SandboxKernelDirectories($packageDirectory, $agentsPackageDirectory))->apply();

$kernel = new SandboxDatabaseTestKernel((string)($_SERVER['APP_ENV'] ?? 'test'), (bool)($_SERVER['APP_DEBUG'] ?? false));
$kernel->boot();
TestContainerRegistry::set($kernel->getContainer());
