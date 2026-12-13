<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Pictures;

use DDD\Domain\AI\Services\Drives\AgentWorkspacePictureReader;
use DDD\Domain\AI\Services\Sandboxes\Agents\Pictures\SandboxWorkspacePictureReaderService;
use DDD\Modules\AgentSandbox\AgentSandboxModule;
use PHPUnit\Framework\TestCase;

/**
 * `consultAdvisor` of ddd-agents reads a check render the workspace holds before the turn's end saves it: the reader
 * takes the paths a tool may name (`work/…`, `/workspace/…`, `drive/work/…`), never one leaving the workspace or
 * naming the runner's folder, and registers only beside a ddd-agents with the reader contract.
 */
class SandboxWorkspacePictureReaderServiceTest extends TestCase
{
    protected function setUp(): void
    {
        // the reader implements the port of ddd-agents after 2.13.0: with an older ddd-agents the class is never loaded
        if (!interface_exists(AgentWorkspacePictureReader::class)) {
            self::markTestSkipped('The installed mgamadeus/ddd-agents has no AgentWorkspacePictureReader.');
        }
    }

    public function testThePathsAToolNamesBecomeWorkspacePaths(): void
    {
        self::assertSame('work/conversation-12/chk-1.png', SandboxWorkspacePictureReaderService::findRelativeWorkspacePath('work/conversation-12/chk-1.png'));
        self::assertSame('work/conversation-12/chk-1.png', SandboxWorkspacePictureReaderService::findRelativeWorkspacePath('/workspace/work/conversation-12/chk-1.png'));
        self::assertSame('work/conversation-12/chk-1.png', SandboxWorkspacePictureReaderService::findRelativeWorkspacePath('drive/work/conversation-12/chk-1.png'));
        self::assertSame('out/cards.png', SandboxWorkspacePictureReaderService::findRelativeWorkspacePath(' ./out/cards.png '));
        self::assertNull(SandboxWorkspacePictureReaderService::findRelativeWorkspacePath('work/../../etc/passwd'));
        self::assertNull(SandboxWorkspacePictureReaderService::findRelativeWorkspacePath('.runner/state.json'));
        self::assertNull(SandboxWorkspacePictureReaderService::findRelativeWorkspacePath('  '));
    }

    public function testTheReaderRegistersOnlyBesideTheContract(): void
    {
        self::assertSame(
            AgentSandboxModule::WORKSPACE_PICTURE_READER_CLASS,
            AgentSandboxModule::getNamespacesRequiringClasses()['DDD\\Domain\\AI\\Services\\Sandboxes\\Agents\\Pictures\\']
        );
        self::assertContains(AgentWorkspacePictureReader::class, class_implements(SandboxWorkspacePictureReaderService::class));
    }
}
