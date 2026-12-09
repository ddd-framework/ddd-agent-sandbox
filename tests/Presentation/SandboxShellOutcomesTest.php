<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Presentation;

use DDD\Domain\AI\Entities\Conversations\Agent\AgentToolCallProvenance;
use DDD\Domain\AI\Entities\Conversations\Messages\Outcomes\ToolCallOutcome;
use DDD\Domain\AI\Entities\Conversations\Messages\Outcomes\ToolCallOutcomeFileReference;
use DDD\Domain\AI\Entities\Conversations\Messages\Outcomes\ToolCallOutcomeTarget;
use DDD\Domain\AI\Entities\Sandboxes\SandboxDriveChange;
use DDD\Domain\AI\Entities\Sandboxes\SandboxDriveChanges;
use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceSyncResult;
use DDD\Presentation\Mcp\Client\Sandbox\Dtos\SandboxToolResponseDto;
use DDD\Presentation\Mcp\Client\Sandbox\Dtos\ShellRequestDto;
use DDD\Presentation\Mcp\Client\Sandbox\SandboxShellMCPPackage;
use DDD\Tests\AgentSandbox\Fakes\SandboxShellMCPPackageWithoutWorkspaceClaim;
use DDD\Tests\AgentSandbox\Fakes\Service\ServiceTransportSandboxWorkspacesService;
use PHPUnit\Framework\TestCase;

/**
 * The outcomes of the workspace tools for the conversation view ("what the agent does in the workspace"): the
 * command with its exit code, a command that keeps running as a job, the saved files, written and edited files; the
 * model's answer stays as it was
 */
class SandboxShellOutcomesTest extends TestCase
{
    // ---- through the tool ----

    public function testAForegroundCommandReportsItsExitCodeAndKeepsItsAnswer(): void
    {
        [$sandboxShellMCPPackage, $sandboxWorkspacesService] = $this->buildPackageAndWorkspace();
        $callProvenance = new AgentToolCallProvenance();

        $responseDto = $this->runShell($sandboxShellMCPPackage, $sandboxWorkspacesService, ['command' => 'echo hi > out/a.txt'], $callProvenance);

        self::assertMatchesRegularExpression('/^exit 0 · 0\.0 s · cwd /m', $responseDto->toLlmMarkdown(), 'the answer is as before');
        $toolCallOutcome = $callProvenance->reportedOutcome;
        self::assertSame('sandbox.commandRan', $toolCallOutcome?->actionKey);
        self::assertSame(ToolCallOutcome::STATUS_DONE, $toolCallOutcome?->status);
        self::assertSame(ToolCallOutcomeTarget::KIND_COMMAND, $toolCallOutcome?->target?->kind);
        self::assertSame('echo hi > out/a.txt', $toolCallOutcome?->target?->label);
        self::assertSame('0', $this->findOrderFactValue($toolCallOutcome, 'sandbox.exitCode'));
    }

    public function testACommandThatKeepsRunningReportsTheStartedJob(): void
    {
        [$sandboxShellMCPPackage, $sandboxWorkspacesService] = $this->buildPackageAndWorkspace();
        $callProvenance = new AgentToolCallProvenance();

        $responseDto = $this->runShell($sandboxShellMCPPackage, $sandboxWorkspacesService, ['command' => 'sleep 40 && npm run build'], $callProvenance);

        self::assertStringContainsString('Still running in the background as job #12', $responseDto->toLlmMarkdown());
        $toolCallOutcome = $callProvenance->reportedOutcome;
        self::assertSame('sandbox.jobStarted', $toolCallOutcome?->actionKey);
        self::assertSame(ToolCallOutcome::STATUS_DONE, $toolCallOutcome?->status);
        $detachedNote = array_values($toolCallOutcome?->notes?->getElements() ?? [])[0] ?? null;
        self::assertSame('sandbox.detached', $detachedNote?->noteKey);
        self::assertSame('#12', $detachedNote?->parameters['job'] ?? null);
        self::assertNull($this->findOrderFactValue($toolCallOutcome, 'sandbox.exitCode'));
    }

    // ---- the outcome rule ----

    public function testAFailedOrStoppedCommandIsNotDone(): void
    {
        $failed = SandboxShellMCPPackage::buildCallOutcome('shell', $this->buildResponse(['exitCode' => '2']), "python3 make.py\n  --all", []);
        self::assertSame(ToolCallOutcome::STATUS_FAILED, $failed?->status);
        self::assertSame('python3 make.py --all', $failed?->target?->label, 'one line');
        self::assertSame('2', $this->findOrderFactValue($failed, 'sandbox.exitCode'));

        $stopped = SandboxShellMCPPackage::buildCallOutcome('shell', $this->buildResponse(['exitCode' => '']), 'sleep 500', []);
        self::assertSame('sandbox.commandRan', $stopped?->actionKey);
        self::assertSame(ToolCallOutcome::STATUS_STOPPED, $stopped?->status, 'no exit code: timed out');
    }

    public function testADirectBackgroundStartAndAJobRequestHaveTheirOwnActions(): void
    {
        $started = SandboxShellMCPPackage::buildCallOutcome('shell', $this->buildResponse(['jobId' => 'j3']), 'npm run build', []);
        self::assertSame('sandbox.jobStarted', $started?->actionKey);
        self::assertSame('j3', array_values($started?->notes?->getElements() ?? [])[0]?->parameters['job'] ?? null);

        $checked = SandboxShellMCPPackage::buildCallOutcome('shell', $this->buildResponse(['jobState' => 'done', 'exitCode' => '1']), '#12', [], true);
        self::assertSame('sandbox.jobChecked', $checked?->actionKey);
        self::assertSame(ToolCallOutcome::STATUS_FAILED, $checked?->status);
        self::assertSame('job #12', $checked?->target?->label);

        $stopped = SandboxShellMCPPackage::buildCallOutcome('shell', $this->buildResponse(['jobState' => 'stopped', 'backgroundJobId' => '12']), '#12', [], true, true);
        self::assertSame('sandbox.jobStopped', $stopped?->actionKey);
        self::assertSame('#12', $stopped?->target?->reference);
    }

    public function testSavedFilesAreCountedAndReferencedWithTheirDriveNode(): void
    {
        $sandboxWorkspaceSyncResult = new SandboxWorkspaceSyncResult();
        $sandboxWorkspaceSyncResult->addChange('out/report.xlsx', SandboxWorkspaceSyncResult::CHANGE_NEW, 5200);
        $sandboxWorkspaceSyncResult->addChange('out/huge.bin', SandboxWorkspaceSyncResult::CHANGE_NOT_SAVED, 900000000);
        $sandboxWorkspaceSyncResult->addChange('tmp.txt', SandboxWorkspaceSyncResult::CHANGE_DELETED, 0);
        $sandboxWorkspaceSyncResult->driveChanges = new SandboxDriveChanges();
        $savedChange = new SandboxDriveChange();
        $savedChange->path = 'out/report.xlsx';
        $savedChange->changeType = SandboxDriveChange::CHANGE_ADDED;
        $savedChange->sizeBytes = 5200;
        $savedChange->driveNodeId = 812;
        $savedChange->mountName = 'library';
        $sandboxWorkspaceSyncResult->driveChanges->add($savedChange);
        $deletedChange = new SandboxDriveChange();
        $deletedChange->path = 'tmp.txt';
        $deletedChange->changeType = SandboxDriveChange::CHANGE_DELETED;
        $sandboxWorkspaceSyncResult->driveChanges->add($deletedChange);

        $toolCallOutcome = SandboxShellMCPPackage::buildCallOutcome('shell', $this->buildResponse(['exitCode' => '0']), 'python3 make.py', [$sandboxWorkspaceSyncResult]);

        self::assertSame(1, $toolCallOutcome?->findCountOfUnit('files'));
        /** @var ToolCallOutcomeFileReference[] $fileReferences */
        $fileReferences = array_values($toolCallOutcome?->fileReferences?->getElements() ?? []);
        self::assertCount(1, $fileReferences);
        self::assertSame('out/report.xlsx', $fileReferences[0]->path);
        self::assertSame(812, $fileReferences[0]->driveNodeId);
        self::assertSame('library', $fileReferences[0]->mountName);
        $issue = array_values($toolCallOutcome?->issues?->getElements() ?? [])[0] ?? null;
        self::assertSame('TOO_LARGE', $issue?->reasonCode);
        self::assertSame('out/huge.bin', $issue?->subjectLabel);
    }

    public function testWrittenAndEditedFilesAreFileTargetsAndReadsReportNothing(): void
    {
        $sandboxWorkspaceSyncResult = new SandboxWorkspaceSyncResult();
        $sandboxWorkspaceSyncResult->addChange('data/list.csv', SandboxWorkspaceSyncResult::CHANGE_CHANGED, 310);

        $written = SandboxShellMCPPackage::buildCallOutcome('writeWorkspaceFile', $this->buildResponse([]), 'data/list.csv', [$sandboxWorkspaceSyncResult]);
        self::assertSame('sandbox.fileWritten', $written?->actionKey);
        self::assertSame(ToolCallOutcomeTarget::KIND_FILE, $written?->target?->kind);
        self::assertSame('data/list.csv', $written?->target?->label);
        self::assertSame(1, $written?->findCountOfUnit('files'));
        self::assertSame(310, array_values($written?->fileReferences?->getElements() ?? [])[0]?->sizeBytes);

        self::assertSame('sandbox.fileEdited', SandboxShellMCPPackage::buildCallOutcome('editWorkspaceFile', $this->buildResponse([]), 'data/list.csv', [])?->actionKey);
        self::assertNull(SandboxShellMCPPackage::buildCallOutcome('readWorkspaceFile', $this->buildResponse([]), 'data/list.csv', []));
        self::assertNull(SandboxShellMCPPackage::buildCallOutcome('searchWorkspaceFiles', $this->buildResponse([]), null, []));
    }

    // ---- helpers ----

    /** @return array{0: SandboxShellMCPPackageWithoutWorkspaceClaim, 1: ServiceTransportSandboxWorkspacesService} */
    protected function buildPackageAndWorkspace(): array
    {
        $sandboxWorkspacesService = new ServiceTransportSandboxWorkspacesService();
        $sandboxWorkspacesService->testableSandboxServiceRunnerTransportService->secondsPerCall = 10.0;
        $sandboxWorkspacesService->createWorkspaceFromFiles('space-7', ['NOTES.md' => "# notes\n"]);
        return [new SandboxShellMCPPackageWithoutWorkspaceClaim(), $sandboxWorkspacesService];
    }

    /** @param array<string, mixed> $arguments */
    protected function runShell(SandboxShellMCPPackageWithoutWorkspaceClaim $sandboxShellMCPPackage, ServiceTransportSandboxWorkspacesService $sandboxWorkspacesService, array $arguments, AgentToolCallProvenance $callProvenance): SandboxToolResponseDto
    {
        $requestDto = new ShellRequestDto();
        foreach ($arguments as $name => $value) {
            $requestDto->$name = $value;
        }
        return $sandboxShellMCPPackage->shell($requestDto, $sandboxWorkspacesService, $callProvenance);
    }

    /** @param array<string, string> $fields */
    protected function buildResponse(array $fields): SandboxToolResponseDto
    {
        $responseDto = new SandboxToolResponseDto();
        foreach ($fields as $fieldName => $value) {
            $responseDto->setField($fieldName, $value);
        }
        return $responseDto;
    }

    protected function findOrderFactValue(?ToolCallOutcome $toolCallOutcome, string $labelKey): ?string
    {
        foreach ($toolCallOutcome?->order?->getElements() ?? [] as $toolCallOutcomeFact) {
            if ($toolCallOutcomeFact->labelKey === $labelKey) {
                return $toolCallOutcomeFact->value;
            }
        }
        return null;
    }
}
