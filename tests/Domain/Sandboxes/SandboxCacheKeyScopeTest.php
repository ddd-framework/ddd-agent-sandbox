<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes;

use DDD\Domain\AI\Services\Sandboxes\Agents\Drive\SandboxDriveWorkspaceStoreService;
use DDD\Domain\AI\Services\Sandboxes\SandboxAdministrationService;
use DDD\Domain\AI\Services\Sandboxes\SandboxManifestWorkspaceStoreService;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Domain\Base\Repo\DB\Doctrine\EntityManagerFactory;
use DDD\Tests\AgentSandbox\Fakes\TestableSandboxWorkspacesService;
use PHPUnit\Framework\TestCase;
use ReflectionClass;
use ReflectionMethod;

/**
 * Cache keys and lock names of the sandbox carry the active database scope (a worker serving several tenants keeps
 * them apart by key) and stay byte-identical without an active scope.
 */
class SandboxCacheKeyScopeTest extends TestCase
{
    protected function tearDown(): void
    {
        EntityManagerFactory::setActiveScope(null);
        parent::tearDown();
    }

    public function testWithoutAnActiveScopeTheKeysAreUnchanged(): void
    {
        EntityManagerFactory::setActiveScope(null);
        self::assertSame(
            [
                'sandboxWorkspace.session.space-7',
                'sandboxWorkspace.lock.claim.space-7',
                'sandboxWorkspace.sessionIndex.all',
                'sandboxWorkspace.administration.storedKeys',
                'sandboxWorkspace.content.space-7.abc',
                'sandboxDrive.binding.space-7',
            ],
            $this->buildAllKeys()
        );

        $sandboxWorkspacesService = new TestableSandboxWorkspacesService();
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-7', ['NOTES.md' => "# notes\n"]);
        $sandboxWorkspacesService->writeWorkspaceFileBytes('space-7', 'out/a.txt', "a\n", 'conversation-1');
        $writtenKeys = array_keys($sandboxWorkspacesService->inMemorySandboxCache->valuesByKey);
        self::assertContains('sandboxWorkspace.sessionIndex.all', $writtenKeys);
        self::assertContains('sandboxWorkspace.dirty.space-7', $writtenKeys);
    }

    public function testTwoScopesGetDistinctKeysAndDoNotSeeEachOthersEntries(): void
    {
        EntityManagerFactory::setActiveScope('tenant-a', '1');
        $keysOfTenantA = $this->buildAllKeys();
        EntityManagerFactory::setActiveScope('tenant-b', '1');
        $keysOfTenantB = $this->buildAllKeys();
        foreach ($keysOfTenantA as $index => $keyOfTenantA) {
            self::assertNotSame($keyOfTenantA, $keysOfTenantB[$index]);
            self::assertStringStartsWith(EntityManagerFactory::buildScopeKey('tenant-a', '1') . '|', $keyOfTenantA);
        }

        // one cache shared by both tenants: the dirty mark written under tenant A is not found under tenant B
        $sandboxWorkspacesService = new TestableSandboxWorkspacesService();
        EntityManagerFactory::setActiveScope('tenant-a', '1');
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-7', ['NOTES.md' => "# notes\n"]);
        $sandboxWorkspacesService->writeWorkspaceFileBytes('space-7', 'out/a.txt', "a\n", 'conversation-1');
        self::assertNotNull($sandboxWorkspacesService->findDirtyMark('space-7'));
        EntityManagerFactory::setActiveScope('tenant-b', '1');
        self::assertNull($sandboxWorkspacesService->findDirtyMark('space-7'), 'tenant B does not see the mark of tenant A');
        foreach (array_keys($sandboxWorkspacesService->inMemorySandboxCache->valuesByKey) as $writtenKey) {
            self::assertStringStartsWith('tenant-a@1|', $writtenKey);
        }
    }

    /** @return string[] the keys of every builder, in a fixed order */
    protected function buildAllKeys(): array
    {
        return [
            $this->callBuilder(SandboxWorkspacesService::class, 'buildCacheKey', 'session', 'space-7'),
            $this->callBuilder(SandboxWorkspacesService::class, 'buildCacheKey', 'lock', 'claim.space-7'),
            $this->callBuilder(SandboxWorkspacesService::class, 'buildCacheKey', 'sessionIndex', 'all'),
            $this->callBuilder(SandboxAdministrationService::class, 'buildStoredKeysCacheKey'),
            $this->callBuilder(SandboxManifestWorkspaceStoreService::class, 'buildContentCacheKey', 'space-7', 'abc'),
            $this->callBuilder(SandboxDriveWorkspaceStoreService::class, 'buildCacheKey', 'binding', 'space-7'),
        ];
    }

    protected function callBuilder(string $className, string $methodName, string ...$arguments): string
    {
        $instance = (new ReflectionClass($className))->newInstanceWithoutConstructor();
        return (string)(new ReflectionMethod($className, $methodName))->invoke($instance, ...$arguments);
    }
}
