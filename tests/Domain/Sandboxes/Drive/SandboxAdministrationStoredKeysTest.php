<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Drive;

use DDD\Domain\AI\Services\Sandboxes\SandboxAdministrationService;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Domain\CloudDrive\Exceptions\DriveServiceUnavailableException;
use DDD\Infrastructure\Exceptions\InternalErrorException;
use DDD\Infrastructure\Exceptions\ServiceUnavailableException;
use DDD\Tests\AgentSandbox\Fakes\Drive\TestableSandboxDriveWorkspaceStoreService;
use PHPUnit\Framework\TestCase;
use Throwable;

/**
 * The administration's list of stored workspaces: a drive store that does not answer (503, the outage of
 * ddd-clouddrive 2.x) or fails (500, ddd-clouddrive 1.x and the manifest store) lists nothing instead of failing the
 * screen, and the empty answer is not cached.
 */
class SandboxAdministrationStoredKeysTest extends TestCase
{
    public function testADriveStoreThatDoesNotAnswerListsNothingAndIsAskedAgain(): void
    {
        $driveStore = $this->buildDriveStoreFailingWith(new ServiceUnavailableException('the drive service does not answer'));
        $sandboxAdministrationService = $this->buildAdministrationService($driveStore->testableSandboxWorkspacesService);

        self::assertSame([], $sandboxAdministrationService->findStoredWorkspaceKeysForTest());
        self::assertSame(['the drive service does not answer'], $sandboxAdministrationService->loggedListingFailures);

        // the outage ends: the next listing asks the store again (the empty answer was not cached)
        $driveStore->listingFailure = null;
        $driveStore->inMemoryManifestStore->manifestsByKey = ['space-3' => [], SandboxWorkspacesService::RESERVED_WORKSPACE_KEY_PREFIX . 'x' => []];
        self::assertSame(['space-3'], $sandboxAdministrationService->findStoredWorkspaceKeysForTest());
    }

    public function testTheDriveOutageOfTheInstalledClouddriveListsNothing(): void
    {
        $driveStore = $this->buildDriveStoreFailingWith(new DriveServiceUnavailableException('the drive is out'));
        $sandboxAdministrationService = $this->buildAdministrationService($driveStore->testableSandboxWorkspacesService);

        self::assertSame([], $sandboxAdministrationService->findStoredWorkspaceKeysForTest());
        self::assertSame(['the drive is out'], $sandboxAdministrationService->loggedListingFailures);
    }

    public function testAFailingStoreStillListsNothing(): void
    {
        $driveStore = $this->buildDriveStoreFailingWith(new InternalErrorException('the store is broken'));
        $sandboxAdministrationService = $this->buildAdministrationService($driveStore->testableSandboxWorkspacesService);

        self::assertSame([], $sandboxAdministrationService->findStoredWorkspaceKeysForTest());
        self::assertSame(['the store is broken'], $sandboxAdministrationService->loggedListingFailures);
    }

    protected function buildDriveStoreFailingWith(Throwable $listingFailure): TestableSandboxDriveWorkspaceStoreService
    {
        $driveStore = new class extends TestableSandboxDriveWorkspaceStoreService {
            public ?Throwable $listingFailure = null;

            public function listWorkspaceKeys(): array
            {
                if ($this->listingFailure !== null) {
                    throw $this->listingFailure;
                }
                return parent::listWorkspaceKeys();
            }
        };
        $driveStore->listingFailure = $listingFailure;
        return $driveStore;
    }

    protected function buildAdministrationService(SandboxWorkspacesService $sandboxWorkspacesService): SandboxAdministrationService
    {
        $sandboxAdministrationService = new class extends SandboxAdministrationService {
            public SandboxWorkspacesService $sandboxWorkspacesService;

            /** @var string[] */
            public array $loggedListingFailures = [];

            /** @return string[] */
            public function findStoredWorkspaceKeysForTest(): array
            {
                return $this->findStoredWorkspaceKeys();
            }

            protected function getSandboxWorkspacesService(): SandboxWorkspacesService
            {
                return $this->sandboxWorkspacesService;
            }

            protected function logStoredKeysListingFailure(InternalErrorException|ServiceUnavailableException $storeListingFailure): void
            {
                $this->loggedListingFailures[] = $storeListingFailure->getMessage();
            }
        };
        $sandboxAdministrationService->sandboxWorkspacesService = $sandboxWorkspacesService;
        return $sandboxAdministrationService;
    }
}
