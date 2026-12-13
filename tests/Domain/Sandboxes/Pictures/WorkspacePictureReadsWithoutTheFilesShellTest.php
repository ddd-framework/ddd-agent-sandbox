<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Pictures;

use DDD\Domain\AI\Exceptions\Conversations\AgentToolCallRefusedTemporarilyException;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Domain\AI\Entities\Sandboxes\SandboxSession;
use DDD\Infrastructure\Exceptions\BadRequestException;
use DDD\Presentation\Mcp\Client\Sandbox\SandboxShellMCPPackage;
use DDD\Tests\AgentSandbox\Fakes\TestableSandboxWorkspacesService;
use PHPUnit\Framework\TestCase;
use ReflectionClass;

/**
 * A picture of the workspace (`viewWorkspaceImages`, the reader `consultAdvisor` uses) is read without the shared files
 * shell: a `shell` or picture call of the same step holds that shell and the runner answers SHELL_BUSY (409). The size
 * comes from the folder's listing, the bytes from the direct read; the cap still holds before the read. A file tool
 * that needs the shell tries again while it is busy and is refused temporarily when it stays busy.
 */
class WorkspacePictureReadsWithoutTheFilesShellTest extends TestCase
{
    /** A 1 × 1 PNG */
    protected const string PNG_BASE64 = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';

    public function testAPictureIsReadWhileTheFilesShellIsBusy(): void
    {
        $sandboxWorkspacesService = $this->buildWorkspaceWithPicture('space-41', 'work/conversation-7/pdfcheck/page-1.png', (string)base64_decode(self::PNG_BASE64));
        $fakeRunner = $sandboxWorkspacesService->fakeSandboxRunnerClientService;
        $fakeRunner->busyAnswersLeftByShellName[SandboxSession::FILES_SHELL_NAME] = 100;
        $executedBefore = count($fakeRunner->executedShellNames);

        $pictureBytes = $this->readViewableImageBytes($sandboxWorkspacesService, 'space-41', 'work/conversation-7/pdfcheck/page-1.png');

        self::assertSame(base64_decode(self::PNG_BASE64), $pictureBytes);
        self::assertCount($executedBefore, $fakeRunner->executedShellNames, 'no command ran: no stat in the files shell');
        self::assertContains('work/conversation-7/pdfcheck', $fakeRunner->listedFolderPaths, 'the size came from the folder\'s listing');
    }

    public function testTheSizeCapHoldsBeforeTheReadAndAMissingFileIsNamed(): void
    {
        $sandboxWorkspacesService = $this->buildWorkspaceWithPicture('space-42', 'work/big.png', str_repeat('x', SandboxShellMCPPackage::MAX_VIEWED_IMAGE_FILE_BYTES + 1));
        $fakeRunner = $sandboxWorkspacesService->fakeSandboxRunnerClientService;
        self::assertSame(SandboxShellMCPPackage::MAX_VIEWED_IMAGE_FILE_BYTES + 1, $sandboxWorkspacesService->findListedWorkspaceFileSize('space-42', 'work/big.png'));
        self::assertNull($sandboxWorkspacesService->findListedWorkspaceFileSize('space-42', 'work/none.png'));
        self::assertNull($sandboxWorkspacesService->findListedWorkspaceFileSize('space-42', 'nowhere/none.png'));

        try {
            $this->readViewableImageBytes($sandboxWorkspacesService, 'space-42', 'work/big.png');
            self::fail('a picture above the cap is refused');
        } catch (BadRequestException $badRequestException) {
            self::assertStringContainsString('render it smaller', $badRequestException->getMessage());
        }
        self::assertNotContains('work/big.png', $fakeRunner->filePathsRead, 'refused before its bytes were read');

        $this->expectException(BadRequestException::class);
        $this->expectExceptionMessage('no such file in the workspace');
        $this->readViewableImageBytes($sandboxWorkspacesService, 'space-42', 'work/none.png');
    }

    public function testAnUnlistedLargeFileIsMeasuredInTheFilesShellAndNeverRead(): void
    {
        $sandboxWorkspacesService = $this->buildWorkspaceWithPicture('space-44', 'work/many/big.png', str_repeat('x', SandboxShellMCPPackage::MAX_VIEWED_IMAGE_FILE_BYTES + 1));
        $fakeRunner = $sandboxWorkspacesService->fakeSandboxRunnerClientService;
        $fakeRunner->truncatedListingFolderPaths = ['work/many'];

        try {
            $this->readViewableImageBytes($sandboxWorkspacesService, 'space-44', 'work/many/big.png');
            self::fail('an unlisted picture above the cap is refused');
        } catch (BadRequestException $badRequestException) {
            self::assertStringContainsString('render it smaller', $badRequestException->getMessage());
        }
        self::assertNotContains('work/many/big.png', $fakeRunner->filePathsRead, 'its bytes never reached PHP');
        self::assertContains(SandboxSession::FILES_SHELL_NAME, $fakeRunner->executedShellNames, 'the listing could not tell: a stat measured it');
    }

    public function testWithoutAListingAndWithTheShellBusyTheReadIsRefusedTemporarily(): void
    {
        $sandboxWorkspacesService = $this->buildWorkspaceWithPicture('space-45', 'work/big.png', str_repeat('x', SandboxShellMCPPackage::MAX_VIEWED_IMAGE_FILE_BYTES + 1));
        $fakeRunner = $sandboxWorkspacesService->fakeSandboxRunnerClientService;
        $fakeRunner->refusesListings = true;
        $fakeRunner->busyAnswersLeftByShellName[SandboxSession::FILES_SHELL_NAME] = 100;

        try {
            $this->readViewableImageBytes($sandboxWorkspacesService, 'space-45', 'work/big.png');
            self::fail('a size nobody can tell is no reason to read the file');
        } catch (AgentToolCallRefusedTemporarilyException $agentToolCallRefusedTemporarilyException) {
            self::assertSame(SandboxWorkspacesService::FILES_SHELL_BUSY_REFUSAL, $agentToolCallRefusedTemporarilyException->getMessage());
        }
        self::assertSame([], $fakeRunner->filePathsRead, 'nothing was read');
    }

    public function testAFolderListedWholeAnswersAMissingFileWithoutTheShell(): void
    {
        $sandboxWorkspacesService = $this->buildWorkspaceWithPicture('space-46', 'work/a.png', (string)base64_decode(self::PNG_BASE64));
        $fakeRunner = $sandboxWorkspacesService->fakeSandboxRunnerClientService;
        $executedBefore = count($fakeRunner->executedShellNames);

        self::assertNull($sandboxWorkspacesService->findWorkspaceFileSizeBeforeRead('space-46', 'work/b.png'));
        self::assertSame(strlen((string)base64_decode(self::PNG_BASE64)), $sandboxWorkspacesService->findWorkspaceFileSizeBeforeRead('space-46', 'work/a.png'));
        self::assertCount($executedBefore, $fakeRunner->executedShellNames);
    }

    public function testAFileToolCommandWaitsForTheBusyShellAndIsRefusedTemporarilyWhenItStaysBusy(): void
    {
        $sandboxWorkspacesService = $this->buildWorkspaceWithPicture('space-43', 'notes.txt', 'n');
        $fakeRunner = $sandboxWorkspacesService->fakeSandboxRunnerClientService;
        $fakeRunner->busyAnswersLeftByShellName[SandboxSession::FILES_SHELL_NAME] = 2;

        $execAnswer = $sandboxWorkspacesService->runFilesToolCommand('space-43', 'true', 15);

        self::assertSame(0, $execAnswer['exitCode']);
        self::assertSame(2, $sandboxWorkspacesService->filesShellBusyPauses);

        $fakeRunner->busyAnswersLeftByShellName[SandboxSession::FILES_SHELL_NAME] = 100;
        try {
            $sandboxWorkspacesService->runFilesToolCommand('space-43', 'true', 15);
            self::fail('a shell that stays busy refuses the call');
        } catch (AgentToolCallRefusedTemporarilyException $agentToolCallRefusedTemporarilyException) {
            self::assertSame(SandboxWorkspacesService::FILES_SHELL_BUSY_REFUSAL, $agentToolCallRefusedTemporarilyException->getMessage());
        }
        self::assertSame(2 + SandboxWorkspacesService::FILES_SHELL_BUSY_ATTEMPTS - 1, $sandboxWorkspacesService->filesShellBusyPauses);
    }

    protected function buildWorkspaceWithPicture(string $workspaceKey, string $relativePath, string $fileBytes): TestableSandboxWorkspacesService
    {
        $sandboxWorkspacesService = new TestableSandboxWorkspacesService();
        $sandboxSession = $sandboxWorkspacesService->ensureSession($workspaceKey);
        $sandboxWorkspacesService->fakeSandboxRunnerClientService->filesBySessionId[$sandboxSession->getRunnerHandle()->sandboxId][$relativePath] = $fileBytes;
        return $sandboxWorkspacesService;
    }

    protected function readViewableImageBytes(SandboxWorkspacesService $sandboxWorkspacesService, string $workspaceKey, string $relativePath): string
    {
        $reflectionClass = new ReflectionClass(SandboxShellMCPPackage::class);
        $sandboxShellMCPPackage = $reflectionClass->newInstanceWithoutConstructor();
        $readMethod = $reflectionClass->getMethod('readViewableImageBytes');
        $readMethod->setAccessible(true);
        return $readMethod->invoke($sandboxShellMCPPackage, $sandboxWorkspacesService, $workspaceKey, $relativePath);
    }
}
