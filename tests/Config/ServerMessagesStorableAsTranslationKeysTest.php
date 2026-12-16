<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Config;

use DDD\Domain\AI\Services\Sandboxes\Agents\Drive\SandboxDriveWorkspaceStoreService;
use PHPUnit\Framework\TestCase;

/**
 * Every server message of the module can be stored as a host's app translation key: at most 255 characters (the key
 * column of the translations) and no markup like `<path>` (a host's import strips it, the key would arrive changed).
 */
class ServerMessagesStorableAsTranslationKeysTest extends TestCase
{
    protected const int MAX_TRANSLATION_KEY_LENGTH = 255;

    protected const string MARKUP_PATTERN = '/<[A-Za-z!\/][^<>]*>/';

    public function testEveryServerMessageKeyFitsTheTranslationKeyColumnAndHoldsNoMarkup(): void
    {
        $serverMessagesManifest = json_decode((string)file_get_contents(dirname(__DIR__, 2) . '/i18n/server-messages.json'), true, 512, JSON_THROW_ON_ERROR);
        self::assertNotEmpty($serverMessagesManifest['keys']);
        foreach ($serverMessagesManifest['keys'] as $serverMessageEntry) {
            $serverMessageKey = (string)$serverMessageEntry['key'];
            self::assertLessThanOrEqual(self::MAX_TRANSLATION_KEY_LENGTH, mb_strlen($serverMessageKey), "too long for a translation key: {$serverMessageKey}");
            self::assertDoesNotMatchRegularExpression(self::MARKUP_PATTERN, $serverMessageKey, "markup in a translation key: {$serverMessageKey}");
        }
    }

    public function testTheCommitNotConfirmedMessageKeepsItsMeaningWithinTheLimit(): void
    {
        $commitNotConfirmedMessage = SandboxDriveWorkspaceStoreService::COMMIT_NOT_CONFIRMED_MESSAGE;
        self::assertLessThanOrEqual(self::MAX_TRANSLATION_KEY_LENGTH, mb_strlen($commitNotConfirmedMessage));
        self::assertDoesNotMatchRegularExpression(self::MARKUP_PATTERN, $commitNotConfirmedMessage);
        foreach (['the commit IS stored in the drive', 'did not confirm it (%s)', 'uncommitted', 'nothing changed', '`drive status`', '`drive diff PATH`', 'before you commit them again'] as $requiredPart) {
            self::assertStringContainsString($requiredPart, $commitNotConfirmedMessage);
        }
    }
}
