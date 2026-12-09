<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Storage;

use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceZones;
use DDD\Domain\AI\Entities\Storage\AgentStoragePlace;
use DDD\Domain\AI\Entities\Storage\AgentStoragePlaces;
use PHPUnit\Framework\TestCase;

/**
 * The sandbox states its zones for `describeStorage`: in a drive workspace every zone is a folder of the own drive and
 * takes the drive's lifetime (the workspace expiry skips drive workspaces, so `out/` keeps no 30 days there); in a
 * manifest workspace the zone lifetimes of SandboxWorkspaceZones; what is never saved lives only as long as the
 * session; nothing while the sandbox is off.
 */
class SandboxStorageFactsProviderServiceTest extends TestCase
{
    public function testADriveWorkspaceTakesEveryZonesLifetimeFromTheDrive(): void
    {
        $agentStoragePlaces = SandboxStorageFactsProviderDouble::create(true, true)->findStoragePlaces(null);

        self::assertSame(['work/<conversation>/', 'out/', 'inbox/', 'lib/ and NOTES.md'], array_slice($this->findLocations($agentStoragePlaces), 0, 4));
        foreach (array_slice($agentStoragePlaces->getElements(), 0, 4) as $agentStoragePlace) {
            self::assertNotNull($agentStoragePlace->lifetimeFromDrivePath, $agentStoragePlace->location . ' lives as its drive folder');
            self::assertSame($agentStoragePlace->drivePathPrefix, $agentStoragePlace->lifetimeFromDrivePath);
            self::assertSame('', $agentStoragePlace->lifetime, 'the drive states the lifetime, never the sandbox');
        }
        self::assertSame('out/', $agentStoragePlaces->findPlaceOfDrivePath('out/report.xlsx')->location);

        // the drive's places resolve them: out/ is a normal folder, work/ the system folder
        $drivePlaces = $this->buildDrivePlaces();
        foreach ($agentStoragePlaces->getElements() as $agentStoragePlace) {
            $drivePlaces->add($agentStoragePlace);
        }
        $drivePlaces->resolveLifetimesFromDrivePaths();
        self::assertSame('until someone deletes it', $drivePlaces->findPlaceOfDrivePath('out/report.xlsx')->lifetime);
        self::assertSame(7, $drivePlaces->findPlaceOfDrivePath('work/conversation-1/a.py')->lifetimeDays);
    }

    public function testAManifestWorkspaceStatesTheZoneLifetimes(): void
    {
        $agentStoragePlaces = SandboxStorageFactsProviderDouble::create(true, false)->findStoragePlaces(null);
        $placesByLocation = [];
        foreach ($agentStoragePlaces->getElements() as $agentStoragePlace) {
            self::assertNull($agentStoragePlace->drivePathPrefix, 'a manifest workspace is no folder of the drive');
            $placesByLocation[$agentStoragePlace->location] = $agentStoragePlace;
        }
        self::assertSame(SandboxWorkspaceZones::SCRATCH_DAYS, $placesByLocation['work/<conversation>/']->lifetimeDays);
        self::assertSame(SandboxWorkspaceZones::RESULT_DAYS, $placesByLocation['out/']->lifetimeDays);
        self::assertStringContainsString(SandboxWorkspaceZones::HANDED_OUT_DAYS . ' days after it was handed out', $placesByLocation['out/']->lifetime);
        self::assertSame(SandboxWorkspaceZones::RESULT_DAYS, $placesByLocation['inbox/']->lifetimeDays);
        self::assertNull($placesByLocation['lib/ and NOTES.md']->lifetimeDays);
        self::assertStringContainsString('quota 200.0 MB', (string)$placesByLocation['lib/ and NOTES.md']->note);
        self::assertStringContainsString('app:agent-sandbox:sessions --expire', $placesByLocation['out/']->cleanedUpBy);
    }

    public function testWhatIsNeverSavedLivesWithTheSessionAndNothingWhileTheSandboxIsOff(): void
    {
        $agentStoragePlaces = SandboxStorageFactsProviderDouble::create(true, true)->findStoragePlaces(null);
        $unsavedPlace = $agentStoragePlaces->getElements()[4];
        self::assertStringStartsWith('/tmp, ', $unsavedPlace->location);
        self::assertStringContainsString('node_modules', $unsavedPlace->location);
        self::assertStringNotContainsString('.preload', $unsavedPlace->location);
        self::assertSame('only while the sandbox session runs', $unsavedPlace->lifetime);

        self::assertSame(0, SandboxStorageFactsProviderDouble::create(false, true)->findStoragePlaces(null)->count());
    }

    /** @return string[] */
    protected function findLocations(AgentStoragePlaces $agentStoragePlaces): array
    {
        return array_map(static fn(AgentStoragePlace $agentStoragePlace): string => $agentStoragePlace->location, $agentStoragePlaces->getElements());
    }

    protected function buildDrivePlaces(): AgentStoragePlaces
    {
        $agentStoragePlaces = new AgentStoragePlaces();
        $normalFolderPlace = new AgentStoragePlace();
        $normalFolderPlace->system = 'Own drive';
        $normalFolderPlace->location = 'own drive';
        $normalFolderPlace->drivePathPrefix = '';
        $normalFolderPlace->lifetime = 'until someone deletes it';
        $agentStoragePlaces->add($normalFolderPlace);
        $workFolderPlace = new AgentStoragePlace();
        $workFolderPlace->system = 'Own drive';
        $workFolderPlace->location = 'work/';
        $workFolderPlace->drivePathPrefix = 'work/';
        $workFolderPlace->lifetimeDays = 7;
        $workFolderPlace->lifetime = '7 days after its last change';
        $agentStoragePlaces->add($workFolderPlace);
        return $agentStoragePlaces;
    }
}
