<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Config;

use DDD\Infrastructure\Cache\Cache;
use PHPUnit\Framework\TestCase;

/**
 * The suite runs inside a host's vendor/, also in a pod whose environment holds the host's cache settings: the
 * bootstrap defines the constants a front controller defines (`APP_PREFIX`, `APP_ROOT_DIR`) and drops the host's
 * `PLATFORM_CACHE_*` values, so a console command of the suite never reaches the host's cache.
 */
class TestBootstrapIsolationTest extends TestCase
{
    public function testTheFrontControllerConstantsAreDefined(): void
    {
        $this->assertTrue(defined('APP_PREFIX'));
        $this->assertTrue(defined('APP_ROOT_DIR'));
    }

    public function testACacheSettingWithThePrefixPlaceholderResolves(): void
    {
        $_ENV['PLATFORM_CACHE_APC_NAMESPACE'] = '%APP_PREFIX%_sandbox';
        try {
            $this->assertSame(APP_PREFIX . '_sandbox', Cache::getCacheConfig(Cache::CACHE_GROUP_APC)['namespace'] ?? null);
        } finally {
            unset($_ENV['PLATFORM_CACHE_APC_NAMESPACE']);
        }
    }

    public function testNoCacheSettingOfTheHostReachesTheSuite(): void
    {
        $cacheVariableNames = array_values(array_filter(
            array_keys(array_merge($_ENV, $_SERVER, getenv())),
            static fn(string $variableName): bool => str_starts_with($variableName, 'PLATFORM_CACHE_')
        ));
        $this->assertSame([], $cacheVariableNames);
    }
}
