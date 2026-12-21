<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Presentation;

use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Infrastructure\Exceptions\BadRequestException;
use DDD\Presentation\Mcp\Client\Sandbox\SandboxShellMCPPackage;
use PHPUnit\Framework\TestCase;
use ReflectionMethod;

/** The pure parts of the shell tools */
class SandboxShellMCPPackageTest extends TestCase
{
    public function testThePackageIdIsTheSkillNameInLowerCase(): void
    {
        self::assertSame('agent.sandbox.shell', SandboxShellMCPPackage::$name);
    }

    /**
     * The model writes its first command from the tool description: it must know that the shell starts in the work
     * folder, not in /workspace (before, relative workspace paths failed on the first call and passed after `exit`).
     */
    public function testTheShellDescriptionNamesTheStartFolderAndAbsolutePaths(): void
    {
        $docComment = preg_replace('/\s*\n\s*\*\s*/', ' ', (string)(new ReflectionMethod(SandboxShellMCPPackage::class, 'shell'))->getDocComment());
        self::assertStringContainsString('The shell starts in the conversation\'s work folder below /workspace/work/, not in /workspace: name the files of the workspace with absolute paths (/workspace/<path>) or cd /workspace first.', $docComment);
        foreach (['python3 out/', '"ls -la out"'] as $relativeExample) {
            self::assertStringNotContainsString($relativeExample, $docComment, 'no example with a workspace path relative to the start folder');
        }
    }

    public function testTheLeftOutLineNamesTheSpillFile(): void
    {
        self::assertStringContainsString('readWorkspaceFile {"path": ".runner/out-2.log", "offset": 41}', SandboxShellMCPPackage::buildLeftOutLine(1000, '.runner/out-2.log', 41));
        self::assertStringContainsString('no copy of the whole output', SandboxShellMCPPackage::buildLeftOutLine(1000, '', 41));
    }

    public function testRunnerFilePathsAreFoundBelowAnyFolder(): void
    {
        self::assertSame('.runner/out-2.log', SandboxShellMCPPackage::findRunnerFilePath('work/conversation-1/.runner/out-2.log'));
        self::assertNull(SandboxShellMCPPackage::findRunnerFilePath('out/report.csv'));
        self::assertNull(SandboxShellMCPPackage::findRunnerFilePath('.runner'));
    }

    public function testTheNumberedViewIsAWindow(): void
    {
        $view = SandboxShellMCPPackage::buildNumberedLinesView('a.txt', "one\ntwo\nthree\n", 2, 1);
        self::assertSame("a.txt · lines 2–2 of 3\n     2│two\nMore: offset 3.", $view);
    }

    public function testOnlyRasterPicturesAreShown(): void
    {
        self::assertSame('PNG', SandboxShellMCPPackage::requireViewableImageFormat("\x89PNG\r\n\x1a\n" . str_repeat("\0", 16)));
        $this->expectException(BadRequestException::class);
        SandboxShellMCPPackage::requireViewableImageFormat('%!PS-Adobe-3.0');
    }

    public function testAFileOfAConnectedDriveIsRefusedWithTheRouteIntoTheOwnDrive(): void
    {
        $normalizePath = new ReflectionMethod(SandboxShellMCPPackage::class, 'normalizePath');
        $sandboxShellMCPPackage = (new \ReflectionClass(SandboxShellMCPPackage::class))->newInstanceWithoutConstructor();
        foreach (['external/178', '/workspace/external/178', './external/178/IMG_0001.jpg'] as $connectedDrivePath) {
            try {
                $normalizePath->invoke($sandboxShellMCPPackage, $connectedDrivePath, 'viewWorkspaceImages');
                self::fail($connectedDrivePath . ' is no workspace path');
            } catch (BadRequestException $badRequestException) {
                self::assertSame(
                    'Nothing done: external/178 is a file of a connected drive, which the sandbox does not reach. Copy it into the own drive first: copyFiles {"paths": ["external/178"], "to": "inbox/<task>"}; at the next sandbox call the copies are below /workspace/inbox/<task>/, use those paths (a deck, a script, viewWorkspaceImages).',
                    $badRequestException->getMessage()
                );
            }
        }
        self::assertSame('externals/notes.md', $normalizePath->invoke($sandboxShellMCPPackage, 'externals/notes.md', 'readWorkspaceFile'), 'other paths stay as they were');
        self::assertSame('external/notes.md', $normalizePath->invoke($sandboxShellMCPPackage, 'external/notes.md', 'readWorkspaceFile'));
    }

    public function testAbsoluteWorkspacePathNamesTheFileUnderWorkspace(): void
    {
        self::assertSame('/workspace/work/zufallszahlen.py', SandboxShellMCPPackage::buildAbsoluteWorkspacePath('work/zufallszahlen.py'));
        self::assertSame('/workspace/out/report.xlsx', SandboxShellMCPPackage::buildAbsoluteWorkspacePath('/out/report.xlsx'));
    }

    public function testShellFolderHintOnlyForWorkFilesOutsideTheShellsFolder(): void
    {
        self::assertSame(
            'the shell starts in /workspace/work/conversation-7/, not here: name this file in the shell as /workspace/work/zufallszahlen.py',
            SandboxShellMCPPackage::buildShellFolderHint('work/zufallszahlen.py', 'conversation-7')
        );
        self::assertNull(SandboxShellMCPPackage::buildShellFolderHint('work/conversation-7/zufallszahlen.py', 'conversation-7'));
        self::assertNull(SandboxShellMCPPackage::buildShellFolderHint('out/report.xlsx', 'conversation-7'));
        self::assertNull(SandboxShellMCPPackage::buildShellFolderHint('work/zufallszahlen.py', ''));
        self::assertNull(SandboxShellMCPPackage::buildShellFolderHint('work/zufallszahlen.py', SandboxWorkspacesService::CONVERSATION_KEY_WITHOUT_CONVERSATION), 'without a conversation the shell starts in /workspace');
        self::assertNull(SandboxShellMCPPackage::buildShellFolderHint('work/zufallszahlen.py', 'a b'), 'a key the work folder is not made for: the shell starts in /workspace');
    }

    public function testConversationFolderAliasResolvesToTheRealFolder(): void
    {
        self::assertSame('work/conversation-7/build.py', SandboxShellMCPPackage::resolveConversationFolderAlias('work/conversation/build.py', 'conversation-7'));
        self::assertSame('work/conversation-7/lib/a.py', SandboxShellMCPPackage::resolveConversationFolderAlias('work/conversation/lib/a.py', 'conversation-7'));
        self::assertSame('work/conversation-7', SandboxShellMCPPackage::resolveConversationFolderAlias('work/conversation', 'conversation-7'));
        self::assertSame('build.py', SandboxShellMCPPackage::resolveConversationFolderAlias('work/conversation/build.py', 'harness'), 'a shell that starts in /workspace');
        self::assertSame('work/conversation-12/build.py', SandboxShellMCPPackage::resolveConversationFolderAlias('work/conversation-12/build.py', 'conversation-7'), 'a real folder stays');
        self::assertSame('work/conversations/a.py', SandboxShellMCPPackage::resolveConversationFolderAlias('work/conversations/a.py', 'conversation-7'));
        self::assertSame('out/report.xlsx', SandboxShellMCPPackage::resolveConversationFolderAlias('out/report.xlsx', 'conversation-7'));
    }

    public function testTheConversationFolderAliasOfACallNamesAFileAndIsCheckedLikeAnyPath(): void
    {
        $resolveMethod = new ReflectionMethod(SandboxShellMCPPackage::class, 'resolveConversationFolderAliasOfCall');
        $sandboxShellMCPPackage = new SandboxShellMCPPackage();
        self::assertSame('work/conversation-7/build.py', $resolveMethod->invoke($sandboxShellMCPPackage, 'work/conversation/build.py', 'conversation-7', 'writeWorkspaceFile'));
        foreach (['conversation-7', SandboxWorkspacesService::CONVERSATION_KEY_WITHOUT_CONVERSATION] as $conversationKey) {
            try {
                $resolveMethod->invoke($sandboxShellMCPPackage, 'work/conversation', $conversationKey, 'writeWorkspaceFile');
                self::fail('the alias alone names no file');
            } catch (BadRequestException $badRequestException) {
                self::assertStringContainsString('work/conversation/build.py', $badRequestException->getMessage());
            }
        }
        try {
            $resolveMethod->invoke($sandboxShellMCPPackage, 'work/conversation/external/42/a.pdf', SandboxWorkspacesService::CONVERSATION_KEY_WITHOUT_CONVERSATION, 'readWorkspaceFile');
            self::fail('for a shell in /workspace the alias resolves to a file of a connected drive');
        } catch (BadRequestException $badRequestException) {
            self::assertStringContainsString('copyFiles', $badRequestException->getMessage());
        }
    }
}
