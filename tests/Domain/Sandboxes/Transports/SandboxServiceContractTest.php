<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Transports;

use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHandle;
use DDD\Domain\AI\Entities\Sandboxes\SandboxServiceContract;
use DDD\Domain\AI\Entities\Sandboxes\SandboxServiceSettings;
use PHPUnit\Framework\TestCase;

/** The service API version check (same major, independent of the package minor), the settings and the handle's cache form */
class SandboxServiceContractTest extends TestCase
{
    public function testTheSameMajorServesAndTheRunnerPackageMinorDoesNotCount(): void
    {
        foreach (['v1', 'V1', 'v1.4', '1.0.0', '1'] as $apiVersion) {
            self::assertTrue(SandboxServiceContract::isCompatibleApiVersion($apiVersion), $apiVersion);
        }
        foreach (['v2', '2.0.0', '0.7.0', '', null, 'latest'] as $apiVersion) {
            self::assertFalse(SandboxServiceContract::isCompatibleApiVersion($apiVersion), (string)$apiVersion);
        }
    }

    public function testTheSettingsNameWhatIsMissingAndCapTheWait(): void
    {
        $sandboxServiceSettings = new SandboxServiceSettings();
        self::assertCount(2, $sandboxServiceSettings->findMissingSettings());
        $sandboxServiceSettings->waitSeconds = 90;
        self::assertSame(60, $sandboxServiceSettings->getEffectiveWaitSeconds());
        $sandboxServiceSettings->waitSeconds = -3;
        self::assertSame(0, $sandboxServiceSettings->getEffectiveWaitSeconds());
        self::assertSame(['X-Gateway-Token' => 'abc'], SandboxServiceSettings::parseExtraHeaders('{"X-Gateway-Token":"abc","bad header":"x"}'));
        self::assertSame(['X-A' => '1'], SandboxServiceSettings::parseExtraHeaders(['X-A' => 1]));
        self::assertSame([], SandboxServiceSettings::parseExtraHeaders('not json'));
    }

    public function testTheHandleSurvivesTheCacheAndKnowsWhenItsTokenExpires(): void
    {
        $sandboxRunnerHandle = SandboxRunnerHandle::forServiceSandbox('https://sandbox.test/v1/sandboxes/sbx_a/', 'sbx_a', 'tok', 1000, 'reports');
        $restoredHandle = SandboxRunnerHandle::fromArray($sandboxRunnerHandle->toArray());
        self::assertEquals($sandboxRunnerHandle, $restoredHandle);
        self::assertSame('https://sandbox.test/v1/sandboxes/sbx_a', $restoredHandle->getAddress());
        self::assertTrue($restoredHandle->isService());
        self::assertTrue($restoredHandle->isTokenExpiring(60, 950));
        self::assertFalse($restoredHandle->isTokenExpiring(60, 900));
        $restoredHandle->token = null;
        self::assertTrue($restoredHandle->isTokenExpiring(60, 0));
        self::assertSame(SandboxRunnerHandle::TRANSPORT_DIRECT, SandboxRunnerHandle::fromArray(['transport' => 'weird'])->transport);
    }
}
