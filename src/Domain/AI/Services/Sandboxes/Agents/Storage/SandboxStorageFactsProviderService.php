<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes\Agents\Storage;

use DDD\Domain\AI\Entities\Conversations\Agent\AgentToolCallProvenance;
use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceZones;
use DDD\Domain\AI\Entities\Storage\AgentStoragePlace;
use DDD\Domain\AI\Entities\Storage\AgentStoragePlaces;
use DDD\Domain\AI\Services\Sandboxes\SandboxLiveWorkspaceStore;
use DDD\Domain\AI\Services\Sandboxes\SandboxRunnerClientService;
use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceSyncResult;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Domain\AI\Services\Storage\AgentStorageFactsProvider;
use DDD\Infrastructure\Services\DDDService;
use DDD\Infrastructure\Services\Service;

/**
 * The sandbox workspace's places for the agent's knowledge of its storage (`describeStorage` of ddd-agents), from the
 * zones of {@see SandboxWorkspaceZones} and the store in force:
 *
 * - a drive workspace (the live store, the workspace of an agent space is the working copy of its own drive): every
 *   zone is a folder of the own drive and lives as the drive keeps that folder (`work/` the drive's system folder,
 *   `out/`, `inbox/`, `lib/` normal folders); the workspace expiry of this package skips such workspaces
 *   ({@see SandboxWorkspacesService::expireWorkspaces()}), so the drive's places state the lifetimes;
 * - a manifest workspace: the zone lifetimes of {@see SandboxWorkspaceZones}, removed by the daily workspace expiry
 *   (`app:agent-sandbox:sessions --expire`).
 *
 * What the shell writes outside the saved paths (`/tmp`, `node_modules`, `.cache`, …) lives only as long as the
 * sandbox session. Nothing while the sandbox is switched off.
 */
class SandboxStorageFactsProviderService extends Service implements AgentStorageFactsProvider
{
    /** @var string The system the places belong to */
    public const string SYSTEM = 'Sandbox workspace (shell)';

    /** @var string Who removes a manifest workspace's expired files */
    public const string WORKSPACE_EXPIRY = 'the daily workspace expiry (app:agent-sandbox:sessions --expire)';

    public function findStoragePlaces(?AgentToolCallProvenance $callProvenance): AgentStoragePlaces
    {
        $agentStoragePlaces = new AgentStoragePlaces();
        if (!$this->isSandboxEnabled()) {
            return $agentStoragePlaces;
        }
        $isDriveWorkspace = $this->isDriveWorkspaceOfCall($callProvenance);
        $workDirectory = SandboxWorkspaceZones::WORK_DIRECTORY . '/';
        $zonePlaces = [
            [$workDirectory . '<conversation>/', $workDirectory, 'the shell\'s start folder: helper scripts and intermediate files of one conversation', 'scratch: under quota pressure the scratch of other conversations goes first'],
            [SandboxWorkspaceZones::ZONE_OUT . '/', SandboxWorkspaceZones::ZONE_OUT . '/', 'results for the owner (`out/<task>/`)', null],
            [SandboxWorkspaceZones::ZONE_INBOX . '/', SandboxWorkspaceZones::ZONE_INBOX . '/', 'uploads and copies of connected-drive files the shell works on (`inbox/<task>/`)', null],
            [
                SandboxWorkspaceZones::ZONE_LIB . '/ and ' . SandboxWorkspacesService::NOTES_PATH,
                SandboxWorkspaceZones::ZONE_LIB . '/',
                'lasting tools, templates, reference data and the conventions of the space',
                'quota ' . SandboxWorkspaceSyncResult::formatBytes(SandboxWorkspaceZones::LIB_QUOTA_BYTES) . '; a human decides what goes when it is full',
            ],
        ];
        foreach ($zonePlaces as [$location, $drivePath, $holds, $note]) {
            $agentStoragePlace = $this->buildPlace($location, $holds, $note);
            if ($isDriveWorkspace) {
                // the zone is a folder of the own drive: the drive states how long it lives
                $agentStoragePlace->drivePathPrefix = $drivePath;
                $agentStoragePlace->lifetimeFromDrivePath = $drivePath;
            } else {
                $this->applyManifestZoneLifetime($agentStoragePlace, SandboxWorkspaceZones::findZoneOfPath($drivePath . 'x'));
            }
            $agentStoragePlaces->add($agentStoragePlace);
        }
        $unsavedPlace = $this->buildPlace(
            '/tmp, ' . implode(', ', array_filter(SandboxWorkspacesService::EXCLUDED_PATH_SEGMENTS, static fn (string $segment): bool => $segment !== SandboxWorkspacesService::PRELOAD_DIRECTORY)),
            'what the shell writes outside the saved paths (caches, installed modules)',
            'never saved: write what must last to a workspace folder'
        );
        $unsavedPlace->lifetime = 'only while the sandbox session runs';
        $unsavedPlace->cleanedUpBy = 'the end of the sandbox session';
        $agentStoragePlaces->add($unsavedPlace);
        return $agentStoragePlaces;
    }

    /** Whether the sandbox may be used here (`AI.Sandbox.runner.enabled`) */
    protected function isSandboxEnabled(): bool
    {
        return $this->getSandboxRunnerClientService()->isSandboxEnabled();
    }

    /**
     * Whether the call's workspace is a drive workspace (the working copy of the agent space's own drive): the store in
     * force is a live store and the call has an agent space or a workspace key of its own (without a call: whether the
     * store is a live one)
     */
    protected function isDriveWorkspaceOfCall(?AgentToolCallProvenance $callProvenance): bool
    {
        if (!$this->getSandboxWorkspacesService()->getWorkspaceStore() instanceof SandboxLiveWorkspaceStore) {
            return false;
        }
        if ($callProvenance === null) {
            return true;
        }
        return (int)($callProvenance->agentSpaceId ?? 0) > 0 || (string)($callProvenance->workspaceKey ?? '') !== '';
    }

    protected function buildPlace(string $location, string $holds, ?string $note): AgentStoragePlace
    {
        $agentStoragePlace = new AgentStoragePlace();
        $agentStoragePlace->system = static::SYSTEM;
        $agentStoragePlace->location = $location;
        $agentStoragePlace->holds = $holds;
        $agentStoragePlace->note = $note;
        return $agentStoragePlace;
    }

    /** The lifetime of a zone of a manifest workspace ({@see SandboxWorkspaceZones}) */
    protected function applyManifestZoneLifetime(AgentStoragePlace $agentStoragePlace, string $zone): void
    {
        $agentStoragePlace->cleanedUpBy = static::WORKSPACE_EXPIRY;
        switch ($zone) {
            case SandboxWorkspaceZones::ZONE_OUT:
                $agentStoragePlace->lifetimeDays = SandboxWorkspaceZones::RESULT_DAYS;
                $agentStoragePlace->lifetime = SandboxWorkspaceZones::RESULT_DAYS . ' days after its last change (' . SandboxWorkspaceZones::HANDED_OUT_DAYS . ' days after it was handed out)';
                return;
            case SandboxWorkspaceZones::ZONE_INBOX:
                $agentStoragePlace->lifetimeDays = SandboxWorkspaceZones::RESULT_DAYS;
                $agentStoragePlace->lifetime = SandboxWorkspaceZones::RESULT_DAYS . ' days after its last change';
                return;
            case SandboxWorkspaceZones::ZONE_LIB:
                $agentStoragePlace->lifetimeDays = null;
                $agentStoragePlace->lifetime = 'until someone deletes it';
                $agentStoragePlace->cleanedUpBy = 'nobody';
                return;
            default:
                $agentStoragePlace->lifetimeDays = SandboxWorkspaceZones::SCRATCH_DAYS;
                $agentStoragePlace->lifetime = SandboxWorkspaceZones::SCRATCH_DAYS . ' days after the conversation\'s last activity';
        }
    }

    protected function getSandboxRunnerClientService(): SandboxRunnerClientService
    {
        /** @var SandboxRunnerClientService $sandboxRunnerClientService */
        $sandboxRunnerClientService = DDDService::instance()->getService(SandboxRunnerClientService::class);
        return $sandboxRunnerClientService;
    }

    protected function getSandboxWorkspacesService(): SandboxWorkspacesService
    {
        /** @var SandboxWorkspacesService $sandboxWorkspacesService */
        $sandboxWorkspacesService = DDDService::instance()->getService(SandboxWorkspacesService::class);
        return $sandboxWorkspacesService;
    }
}
