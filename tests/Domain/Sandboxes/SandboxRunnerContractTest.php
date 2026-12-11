<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerContract;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHealth;
use PHPUnit\Framework\TestCase;

class SandboxRunnerContractTest extends TestCase
{
    public function testFromOneOnTheMajorMustMatchTheContract(): void
    {
        [$contractMajor, $contractMinor] = array_map('intval', explode('.', SandboxRunnerContract::CONTRACT_VERSION));
        self::assertGreaterThanOrEqual(1, $contractMajor);
        self::assertTrue(SandboxRunnerContract::isCompatibleContractVersion(SandboxRunnerContract::CONTRACT_VERSION));
        self::assertTrue(SandboxRunnerContract::isCompatibleContractVersion(SandboxRunnerContract::MINIMUM_CONTRACT_VERSION));
        self::assertTrue(SandboxRunnerContract::isCompatibleContractVersion($contractMajor . '.' . $contractMinor . '.27'));
        self::assertTrue(SandboxRunnerContract::isCompatibleContractVersion($contractMajor . '.' . ($contractMinor + 1) . '.0'), 'a later minor of the same major');
        self::assertTrue(SandboxRunnerContract::isCompatibleContractVersion($contractMajor . '.' . $contractMinor . '.3-rc.1'));
        self::assertFalse(SandboxRunnerContract::isCompatibleContractVersion(($contractMajor + 1) . '.0.0'));
        self::assertTrue(SandboxRunnerContract::isCompatibleContractVersion('0.8.0'), 'a runner of the 0.x minor of the minimum (same protocol)');
        self::assertTrue(SandboxRunnerContract::isCompatibleContractVersion('0.8.38'));
        self::assertFalse(SandboxRunnerContract::isCompatibleContractVersion('0.7.9'), 'below the minimum');
        self::assertFalse(SandboxRunnerContract::isCompatibleContractVersion('0.9.0'), 'another 0.x minor');
        self::assertFalse(SandboxRunnerContract::isCompatibleContractVersion('0.0.0-dev'));
        self::assertFalse(SandboxRunnerContract::isCompatibleContractVersion(null));
        self::assertFalse(SandboxRunnerContract::isCompatibleContractVersion('latest'));
    }

    /**
     * 2.0 broke the deployment (session namespaces, keys per audience, the ledger), not the runner's HTTP contract: the
     * minimum stays, so a 2.x package still reads 1.x and 0.8.x runners (the order of a rollout does not matter to the
     * check), and refuses a later major.
     */
    public function testAMajorThatKeepsTheContractAcceptsTheRunnersOfEarlierMajors(): void
    {
        $twoMajorContract = new class extends SandboxRunnerContract {
            public const string CONTRACT_VERSION = '2.0.0';
            public const string MINIMUM_CONTRACT_VERSION = '0.8.0';
        };
        self::assertTrue($twoMajorContract::isCompatibleContractVersion('2.0.0'));
        self::assertTrue($twoMajorContract::isCompatibleContractVersion('2.3.1'));
        self::assertTrue($twoMajorContract::isCompatibleContractVersion('1.0.2'), 'a runner of the previous major');
        self::assertTrue($twoMajorContract::isCompatibleContractVersion('0.8.38'));
        self::assertTrue($twoMajorContract::isCompatibleContractVersion('2.0.0-dev'));
        self::assertFalse($twoMajorContract::isCompatibleContractVersion('3.0.0'), 'a later major');
        self::assertFalse($twoMajorContract::isCompatibleContractVersion('0.9.0'), 'another 0.x minor');
        self::assertFalse($twoMajorContract::isCompatibleContractVersion('0.7.9'));
        $breakingMajorContract = new class extends SandboxRunnerContract {
            public const string CONTRACT_VERSION = '3.0.0';
            public const string MINIMUM_CONTRACT_VERSION = '3.0.0';
        };
        self::assertFalse($breakingMajorContract::isCompatibleContractVersion('2.9.0'), 'a major that breaks the contract raises the minimum');
        self::assertTrue($breakingMajorContract::isCompatibleContractVersion('3.1.0'));
    }

    public function testWhileTheMajorIsZeroTheMinorMustMatchTheContract(): void
    {
        $zeroMajorContract = new class extends SandboxRunnerContract {
            public const string CONTRACT_VERSION = '0.8.38';
            public const string MINIMUM_CONTRACT_VERSION = '0.8.0';
        };
        self::assertTrue($zeroMajorContract::isCompatibleContractVersion('0.8.0'));
        self::assertTrue($zeroMajorContract::isCompatibleContractVersion('0.8.40'));
        self::assertFalse($zeroMajorContract::isCompatibleContractVersion('0.7.9'));
        self::assertFalse($zeroMajorContract::isCompatibleContractVersion('0.9.0'));
        self::assertFalse($zeroMajorContract::isCompatibleContractVersion('1.0.0'));
    }

    public function testTheMinimumIsOfTheContractsMajorOrTheZeroMinorBeforeIt(): void
    {
        [$contractMajor, $contractMinor] = array_map('intval', explode('.', SandboxRunnerContract::CONTRACT_VERSION));
        [$minimumMajor, $minimumMinor] = array_map('intval', explode('.', SandboxRunnerContract::MINIMUM_CONTRACT_VERSION));
        self::assertTrue($minimumMajor === $contractMajor || ($contractMajor >= 1 && $minimumMajor < $contractMajor), 'the minimum is of the contract\'s major, or from 1.x on an earlier version that speaks the same contract');
        self::assertLessThanOrEqual(0, version_compare(SandboxRunnerContract::MINIMUM_CONTRACT_VERSION, SandboxRunnerContract::CONTRACT_VERSION));
        if ($contractMajor === 0) {
            self::assertSame($contractMinor, $minimumMinor, 'raise MINIMUM_CONTRACT_VERSION with every 0.x minor');
        }
    }

    /**
     * At a release the constant is the package version (the release workflow refuses anything else). Between releases
     * composer.json keeps the last released version (only the release sets it) while the constant may already name the
     * contract being built: never older than the package, at most the next minor or patch, or the next major's x.0.0.
     */
    public function testTheContractVersionIsThePackageVersionOrTheOneBeingBuilt(): void
    {
        $composerJson = json_decode((string)file_get_contents(dirname(__DIR__, 3) . '/composer.json'), true);
        $packageVersion = (string)SandboxRunnerContract::extractCoreVersion($composerJson['version']);
        self::assertGreaterThanOrEqual(0, version_compare(SandboxRunnerContract::CONTRACT_VERSION, $packageVersion));
        [$packageMajor, $packageMinor] = array_map('intval', explode('.', $packageVersion));
        [$contractMajor, $contractMinor] = array_map('intval', explode('.', SandboxRunnerContract::CONTRACT_VERSION));
        if ($contractMajor === $packageMajor + 1) {
            // the next major being built: its first version
            self::assertSame(SandboxRunnerContract::CONTRACT_VERSION, $contractMajor . '.0.0');
            return;
        }
        self::assertSame($packageMajor, $contractMajor);
        self::assertLessThanOrEqual($packageMinor + 1, $contractMinor);
    }

    public function testADevRunnerOfTheContractIsCompatible(): void
    {
        self::assertTrue(SandboxRunnerContract::isCompatibleContractVersion(SandboxRunnerContract::CONTRACT_VERSION . '-dev'));
    }

    public function testHealthzIsRead(): void
    {
        $sandboxRunnerHealth = SandboxRunnerHealth::fromArray([
            'status' => 'ok',
            'state' => 'free',
            'contractVersion' => '0.1.0',
            'toolkit' => 'full',
            'imageConfigHash' => 'abc',
            'capabilities' => ['drive' => true, 'fuse' => false, 'transferProxy' => true],
            'limits' => ['quotaBytes' => 100, 'maxJobs' => 4, 'unknown' => 1],
        ], '10.0.0.1:8080', 200);
        self::assertTrue($sandboxRunnerHealth->isReady());
        self::assertTrue($sandboxRunnerHealth->supportsDrive);
        self::assertFalse($sandboxRunnerHealth->supportsFuse);
        self::assertSame(100, $sandboxRunnerHealth->limits->quotaBytes);
        self::assertSame(4, $sandboxRunnerHealth->limits->maxJobs);
        self::assertFalse(SandboxRunnerHealth::fromArray(['status' => 'broken'], 'a', 503)->isReady());
    }
}
