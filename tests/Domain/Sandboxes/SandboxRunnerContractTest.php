<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerContract;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHealth;
use PHPUnit\Framework\TestCase;

class SandboxRunnerContractTest extends TestCase
{
    public function testWhileTheMajorIsZeroTheMinorMustMatchTheContract(): void
    {
        [$contractMajor, $contractMinor] = array_map('intval', explode('.', SandboxRunnerContract::CONTRACT_VERSION));
        $sameMinor = $contractMajor . '.' . $contractMinor;
        self::assertTrue(SandboxRunnerContract::isCompatibleContractVersion(SandboxRunnerContract::CONTRACT_VERSION));
        self::assertTrue(SandboxRunnerContract::isCompatibleContractVersion(SandboxRunnerContract::MINIMUM_CONTRACT_VERSION));
        self::assertTrue(SandboxRunnerContract::isCompatibleContractVersion($sameMinor . '.0'));
        self::assertTrue(SandboxRunnerContract::isCompatibleContractVersion($sameMinor . '.27'));
        self::assertTrue(SandboxRunnerContract::isCompatibleContractVersion($sameMinor . '.3-rc.1'));
        self::assertFalse(SandboxRunnerContract::isCompatibleContractVersion($contractMajor . '.' . ($contractMinor - 1) . '.9'));
        self::assertFalse(SandboxRunnerContract::isCompatibleContractVersion($contractMajor . '.' . ($contractMinor + 1) . '.0'));
        self::assertFalse(SandboxRunnerContract::isCompatibleContractVersion(($contractMajor + 1) . '.' . $contractMinor . '.0'));
        self::assertFalse(SandboxRunnerContract::isCompatibleContractVersion('0.0.0-dev'));
        self::assertFalse(SandboxRunnerContract::isCompatibleContractVersion(null));
        self::assertFalse(SandboxRunnerContract::isCompatibleContractVersion('latest'));
    }

    public function testTheMinimumKeepsTheContractsMinorWhileZeroX(): void
    {
        [$contractMajor, $contractMinor] = array_map('intval', explode('.', SandboxRunnerContract::CONTRACT_VERSION));
        [$minimumMajor, $minimumMinor] = array_map('intval', explode('.', SandboxRunnerContract::MINIMUM_CONTRACT_VERSION));
        self::assertSame($contractMajor, $minimumMajor);
        self::assertLessThanOrEqual(0, version_compare(SandboxRunnerContract::MINIMUM_CONTRACT_VERSION, SandboxRunnerContract::CONTRACT_VERSION));
        if ($contractMajor === 0) {
            self::assertSame($contractMinor, $minimumMinor, 'raise MINIMUM_CONTRACT_VERSION with every 0.x minor');
        }
    }

    /**
     * At a release the constant is the package version (the release workflow refuses anything else). Between releases
     * composer.json keeps the last released version (only the release sets it) while the constant may already name the
     * contract being built: never older than the package, at most the next minor or patch.
     */
    public function testTheContractVersionIsThePackageVersionOrTheOneBeingBuilt(): void
    {
        $composerJson = json_decode((string)file_get_contents(dirname(__DIR__, 3) . '/composer.json'), true);
        $packageVersion = (string)SandboxRunnerContract::extractCoreVersion($composerJson['version']);
        self::assertGreaterThanOrEqual(0, version_compare(SandboxRunnerContract::CONTRACT_VERSION, $packageVersion));
        [$packageMajor, $packageMinor] = array_map('intval', explode('.', $packageVersion));
        [$contractMajor, $contractMinor] = array_map('intval', explode('.', SandboxRunnerContract::CONTRACT_VERSION));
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
