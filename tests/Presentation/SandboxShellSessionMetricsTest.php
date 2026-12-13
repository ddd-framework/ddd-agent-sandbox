<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Presentation;

use DDD\Domain\AI\Entities\Conversations\Agent\AgentToolCallProvenance;
use DDD\Presentation\Mcp\Client\Sandbox\Dtos\SandboxToolResponseDto;
use DDD\Presentation\Mcp\Client\Sandbox\Dtos\ShellRequestDto;
use DDD\Presentation\Mcp\Client\Sandbox\SandboxShellMCPPackage;
use DDD\Tests\AgentSandbox\Fakes\RecordingSandboxCallSessionFactsListener;
use DDD\Tests\AgentSandbox\Fakes\SandboxShellMCPPackageWithOpenSessionMetrics;
use DDD\Tests\AgentSandbox\Fakes\SandboxShellMCPPackageWithoutWorkspaceClaim;
use DDD\Tests\AgentSandbox\Fakes\Service\ServiceTransportSandboxWorkspacesService;
use PHPUnit\Framework\TestCase;

/**
 * Every workspace call stores its session facts on its tool row through ddd-agents' call metrics: whether it claimed a
 * session, whether it ran on a restarted one, and how long the claim took
 */
class SandboxShellSessionMetricsTest extends TestCase
{
    protected function setUp(): void
    {
        if (!method_exists(AgentToolCallProvenance::class, 'reportMetric')) {
            self::markTestSkipped('the installed ddd-agents takes no call metrics');
        }
    }

    public function testTheFactsAreReportedAsMetrics(): void
    {
        $callProvenance = new AgentToolCallProvenance();

        SandboxShellMCPPackage::reportSessionMetricsOfCall($callProvenance, true, false, -5);

        self::assertSame(1, $callProvenance->reportedMetrics?->findValueOfMetric(SandboxShellMCPPackage::METRIC_CLAIMED_SESSION));
        self::assertSame(0, $callProvenance->reportedMetrics?->findValueOfMetric(SandboxShellMCPPackage::METRIC_RESTARTED_SESSION));
        self::assertSame(0, $callProvenance->reportedMetrics?->findValueOfMetric(SandboxShellMCPPackage::METRIC_CLAIM_MS), 'never negative');
    }

    public function testAShellThatClaimsReportsTheClaimAndTheNextCallOnTheSessionDoesNot(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-7', ['NOTES.md' => "# notes\n"]);

        $firstCallProvenance = new AgentToolCallProvenance();
        $firstResponseDto = $this->runShell($sandboxWorkspacesService, 'echo one', $firstCallProvenance);
        $secondCallProvenance = new AgentToolCallProvenance();
        $this->runShell($sandboxWorkspacesService, 'echo two', $secondCallProvenance);

        // the shell reserves its place (the claim) and then runs on the claimed session: the claim stays the call's
        self::assertSame(1, $firstCallProvenance->reportedMetrics?->findValueOfMetric(SandboxShellMCPPackage::METRIC_CLAIMED_SESSION));
        self::assertSame('true', $firstResponseDto->fields['claimedSession'] ?? null, 'the response field names the same fact');
        self::assertSame((int)($firstResponseDto->fields['claimMs'] ?? -1), $firstCallProvenance->reportedMetrics?->findValueOfMetric(SandboxShellMCPPackage::METRIC_CLAIM_MS));
        self::assertSame(
            ['sandbox.claimMs' => ['value' => 0, 'calls' => 1], 'sandbox.claimedSession' => ['value' => 0, 'calls' => 1], 'sandbox.restartedSession' => ['value' => 0, 'calls' => 1]],
            $secondCallProvenance->reportedMetrics?->toEventPayload()
        );
    }

    public function testTheWorkspaceServiceTellsTheListenerRightAfterTheClaim(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-7', ['NOTES.md' => "# notes\n"]);
        $sandboxWorkspacesService->releaseSession('space-7');
        $recordingListener = new RecordingSandboxCallSessionFactsListener();
        $sandboxWorkspacesService->setCallSessionFactsListener($recordingListener);
        $sandboxWorkspacesService->startCallTimings();

        $sandboxWorkspacesService->ensureSession('space-7');
        $sandboxWorkspacesService->ensureSession('space-7');

        self::assertSame(['claimed=1 restarted=0'], $recordingListener->noticeLines, 'one notice, at the claim; finding the session again says nothing');
        self::assertSame([$sandboxWorkspacesService->callClaimMilliseconds], $recordingListener->claimMillisecondsOfNotices);

        $sandboxWorkspacesService->setCallSessionFactsListener(null);
        $sandboxWorkspacesService->releaseSession('space-7');
        $sandboxWorkspacesService->ensureSession('space-7');
        self::assertCount(1, $recordingListener->noticeLines, 'a removed listener hears nothing');
    }

    public function testACallThatNeverFinishesKeepsItsClaimAndTheEndOfACallCountsItOnce(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-7', ['NOTES.md' => "# notes\n"]);
        $sandboxWorkspacesService->releaseSession('space-7');
        $sandboxShellMCPPackage = new SandboxShellMCPPackageWithOpenSessionMetrics();
        $callProvenance = new AgentToolCallProvenance();
        $sandboxShellMCPPackage->openSessionMetricsOfCall($sandboxWorkspacesService, $callProvenance);
        $sandboxWorkspacesService->startCallTimings();

        // the claim, then the call times out: no finishResponse
        $sandboxWorkspacesService->ensureSession('space-7');

        self::assertSame(1, $callProvenance->reportedMetrics?->findValueOfMetric(SandboxShellMCPPackage::METRIC_CLAIMED_SESSION), 'stored at the claim');
        self::assertSame($sandboxWorkspacesService->callClaimMilliseconds, $callProvenance->reportedMetrics?->findValueOfMetric(SandboxShellMCPPackage::METRIC_CLAIM_MS));

        // the end of a call reports the facts of the whole call again: replaced, not added
        $sandboxShellMCPPackage->noteSessionFactsOfCall(true, false, $sandboxWorkspacesService->callClaimMilliseconds);
        self::assertSame(1, $callProvenance->reportedMetrics?->findValueOfMetric(SandboxShellMCPPackage::METRIC_CLAIMED_SESSION));
        self::assertSame($sandboxWorkspacesService->callClaimMilliseconds, $callProvenance->reportedMetrics?->findValueOfMetric(SandboxShellMCPPackage::METRIC_CLAIM_MS));
        self::assertSame(3, $callProvenance->reportedMetrics?->count());
    }

    public function testAFinishedShellCallCountsItsClaimOnceAndEndsTheListening(): void
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-7', ['NOTES.md' => "# notes\n"]);
        $sandboxWorkspacesService->releaseSession('space-7');
        $callProvenance = new AgentToolCallProvenance();

        $this->runShell($sandboxWorkspacesService, 'echo one', $callProvenance);

        self::assertSame(1, $callProvenance->reportedMetrics?->findValueOfMetric(SandboxShellMCPPackage::METRIC_CLAIMED_SESSION));
        self::assertSame(3, $callProvenance->reportedMetrics?->count());
        // after the call the service tells nobody: a later claim does not reach the finished call
        $sandboxWorkspacesService->releaseSession('space-7');
        $sandboxWorkspacesService->startCallTimings();
        $sandboxWorkspacesService->ensureSession('space-7');
        self::assertSame(1, $callProvenance->reportedMetrics?->findValueOfMetric(SandboxShellMCPPackage::METRIC_CLAIMED_SESSION));
    }

    protected function runShell(ServiceTransportSandboxWorkspacesService $sandboxWorkspacesService, string $command, AgentToolCallProvenance $callProvenance): SandboxToolResponseDto
    {
        $requestDto = new ShellRequestDto();
        $requestDto->command = $command;
        return (new SandboxShellMCPPackageWithoutWorkspaceClaim())->shell($requestDto, $sandboxWorkspacesService, $callProvenance);
    }
}
