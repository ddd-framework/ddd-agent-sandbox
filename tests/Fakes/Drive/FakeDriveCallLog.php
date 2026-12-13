<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes\Drive;

/**
 * The calls the drive fakes answered in place of the drive service: each is one request of the real client, so a test
 * counts what a claim, pull or `drive get` would send.
 */
class FakeDriveCallLog
{
    /** @var string[] The fake methods called, in order */
    public static array $calls = [];

    public static function record(string $method): void
    {
        static::$calls[] = $method;
    }

    public static function reset(): void
    {
        static::$calls = [];
    }

    public static function count(): int
    {
        return count(static::$calls);
    }

    /** @return int[] calls by method */
    public static function countByMethod(): array
    {
        return array_count_values(static::$calls);
    }
}
