<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes;

use DDD\Infrastructure\Exceptions\InternalErrorException;
use DDD\Tests\AgentSandbox\Fakes\TestableSandboxWorkspacesService;
use PHPUnit\Framework\TestCase;

/**
 * One workspace that cannot be saved never stops the sweep of the others, and its session (the only copy of what is
 * not saved yet) is never forgotten: before, the first failing save ended the sweep (the worker exited 1 every run,
 * no other workspace was flushed or released) and a failed release forgot the session, losing its unsaved files.
 */
class SandboxSweepFailuresTest extends TestCase
{
    protected function buildServiceWithTwoDirtyIdleWorkspaces(): TestableSandboxWorkspacesService
    {
        $sandboxWorkspacesService = new TestableSandboxWorkspacesService();
        $sandboxWorkspacesService->fakeSandboxRunnerClientService->runnerAddresses = ['10.0.0.1:8080', '10.0.0.2:8080'];
        $sandboxWorkspacesService->writeWorkspaceFileBytes('space-1', 'out/zahl.txt', '12345', 'conversation-1');
        $sandboxWorkspacesService->writeWorkspaceFileBytes('space-2', 'out/report.txt', 'fine', 'conversation-2');
        foreach (['space-1', 'space-2'] as $workspaceKey) {
            $cachedSession = $sandboxWorkspacesService->findSession($workspaceKey);
            $cachedSession->lastUsedAt = time() - 3600;
            $sandboxWorkspacesService->inMemorySandboxCache->set('sandboxWorkspace.session.' . $workspaceKey, $cachedSession->toArray());
            $dirtyMark = $sandboxWorkspacesService->findDirtyMark($workspaceKey);
            $dirtyMark->since = time() - 600;
            $sandboxWorkspacesService->inMemorySandboxCache->set('sandboxWorkspace.dirty.' . $workspaceKey, $dirtyMark->toCachedValue());
        }
        self::assertTrue($sandboxWorkspacesService->findDirtyMark('space-1')->isOlderThan(60), 'the test ages the unsaved mark');
        return $sandboxWorkspacesService;
    }

    public function testAWorkspaceThatCannotBeSavedNeverStopsTheSweepOfTheOthers(): void
    {
        $sandboxWorkspacesService = $this->buildServiceWithTwoDirtyIdleWorkspaces();
        $failingSessionId = $sandboxWorkspacesService->findSession('space-1')->sessionId;
        $sandboxWorkspacesService->fakeSandboxRunnerClientService->failingSaveSessionIds = [$failingSessionId];

        $sandboxSweepResult = $sandboxWorkspacesService->sweepWorkspaces();

        self::assertSame(['space-2'], $sandboxSweepResult->flushedWorkspaceKeys);
        self::assertSame(['space-2'], $sandboxSweepResult->releasedWorkspaceKeys);
        self::assertTrue($sandboxWorkspacesService->getSavedManifestFromStore('space-2')->files->hasPath('out/report.txt'), 'the other workspace is saved');
        self::assertCount(2, $sandboxSweepResult->failedLines, 'the flush and the idle release of space-1, each once');
        foreach ($sandboxSweepResult->failedLines as $failedLine) {
            self::assertStringStartsWith('space-1: ', $failedLine);
        }
    }

    public function testAFailedSaveKeepsTheSessionAndItsMarkForTheNextSweep(): void
    {
        $sandboxWorkspacesService = $this->buildServiceWithTwoDirtyIdleWorkspaces();
        $failingSessionId = $sandboxWorkspacesService->findSession('space-1')->sessionId;
        $fakeRunner = $sandboxWorkspacesService->fakeSandboxRunnerClientService;
        $fakeRunner->failingSaveSessionIds = [$failingSessionId];

        $sandboxWorkspacesService->sweepWorkspaces();

        self::assertNotNull($sandboxWorkspacesService->findSession('space-1'), 'the session is the only copy of the unsaved file');
        self::assertNotNull($sandboxWorkspacesService->findDirtyMark('space-1'));
        self::assertSame('12345', $fakeRunner->filesBySessionId[$failingSessionId]['out/zahl.txt']);

        // the cause goes away: the next sweep saves and releases it
        $fakeRunner->failingSaveSessionIds = [];
        $sandboxSweepResult = $sandboxWorkspacesService->sweepWorkspaces();

        self::assertSame([], $sandboxSweepResult->failedLines);
        self::assertSame(['space-1'], $sandboxSweepResult->releasedWorkspaceKeys);
        self::assertTrue($sandboxWorkspacesService->getSavedManifestFromStore('space-1')->files->hasPath('out/zahl.txt'));
    }

    public function testAnExplicitReleaseWhoseSaveFailsThrowsAndKeepsTheSession(): void
    {
        $sandboxWorkspacesService = $this->buildServiceWithTwoDirtyIdleWorkspaces();
        $sandboxWorkspacesService->fakeSandboxRunnerClientService->failingSaveSessionIds = [$sandboxWorkspacesService->findSession('space-1')->sessionId];

        try {
            $sandboxWorkspacesService->releaseSession('space-1');
            self::fail('a failed save was reported as a release');
        } catch (InternalErrorException) {
            self::assertNotNull($sandboxWorkspacesService->findSession('space-1'));
        }
    }

    public function testASessionTheRunnerLostIsStillForgotten(): void
    {
        $sandboxWorkspacesService = $this->buildServiceWithTwoDirtyIdleWorkspaces();
        $sandboxWorkspacesService->fakeSandboxRunnerClientService->dropSessionOf('10.0.0.1:8080');

        self::assertTrue($sandboxWorkspacesService->releaseSession('space-1'));
        self::assertNull($sandboxWorkspacesService->findSession('space-1'));
    }
}
