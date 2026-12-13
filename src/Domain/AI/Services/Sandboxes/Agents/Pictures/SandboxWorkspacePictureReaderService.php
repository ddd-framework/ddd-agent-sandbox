<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes\Agents\Pictures;

use DDD\Domain\AI\Entities\Conversations\Agent\AgentToolCallProvenance;
use DDD\Domain\AI\Entities\MCPPackages\ToolResultImage;
use DDD\Domain\AI\Services\Drives\AgentWorkspacePictureReader;
use DDD\Domain\AI\Services\Sandboxes\Agents\SandboxAgentWorkspaceKeysService;
use DDD\Domain\AI\Services\Sandboxes\SandboxImageRenditionsService;
use DDD\Domain\AI\Services\Sandboxes\SandboxRunnerClientService;
use DDD\Domain\AI\Services\Sandboxes\SandboxWorkspacesService;
use DDD\Infrastructure\Exceptions\BadRequestException;
use DDD\Infrastructure\Services\DDDService;
use DDD\Infrastructure\Services\Service;
use DDD\Presentation\Mcp\Client\Sandbox\SandboxShellMCPPackage;

/**
 * A picture of the call's live workspace for a tool of ddd-agents that names files by path (`consultAdvisor`): a check
 * render a shell step wrote a moment ago (`work/<conversation>/check-1.png`) is read from the workspace like
 * `viewWorkspaceImages` reads it, before the turn's end saves it. The size comes from the folder's listing, the bytes
 * from the runner's direct read, so a busy shell of the same step does not fail it; only a file the listing cannot tell
 * about is measured in the files shell first. Registered only beside a ddd-agents that has the
 * reader contract (`AgentSandboxModule::getNamespacesRequiringClasses()`).
 */
class SandboxWorkspacePictureReaderService extends Service implements AgentWorkspacePictureReader
{
    /** @var string[] Prefixes a tool may put before a workspace path: the workspace root, the own drive */
    public const array PATH_PREFIXES = ['/workspace/', 'drive/', './'];

    public function findWorkspacePictureForModel(AgentToolCallProvenance $callProvenance, string $path, int $maxEdgePixels): ?ToolResultImage
    {
        $relativePath = static::findRelativeWorkspacePath($path);
        if ($relativePath === null || !$this->getSandboxRunnerClientService()->isSandboxEnabled()) {
            return null;
        }
        /** @var SandboxAgentWorkspaceKeysService $sandboxAgentWorkspaceKeysService */
        $sandboxAgentWorkspaceKeysService = DDDService::instance()->getService(SandboxAgentWorkspaceKeysService::class);
        /** @var SandboxWorkspacesService $sandboxWorkspacesService */
        $sandboxWorkspacesService = DDDService::instance()->getService(SandboxWorkspacesService::class);
        $workspaceKey = $sandboxAgentWorkspaceKeysService->resolveWorkspaceKeyOfCall($callProvenance);
        $sandboxWorkspacesService->setCallContext($sandboxAgentWorkspaceKeysService->buildCallContext(
            $callProvenance,
            $workspaceKey,
            $sandboxAgentWorkspaceKeysService->resolveConversationKeyOfCall($callProvenance)
        ));
        // the size from the folder's listing, without the shared files shell a shell or picture call of the same step
        // may hold (SHELL_BUSY); only a file the listing cannot tell about is measured in that shell, never read unbounded
        $fileSize = $sandboxWorkspacesService->findWorkspaceFileSizeBeforeRead($workspaceKey, $relativePath);
        if ($fileSize === null) {
            return null;
        }
        SandboxShellMCPPackage::requireViewableImageSize($fileSize);
        $imageBytes = $sandboxWorkspacesService->readWorkspaceFileBytes($workspaceKey, $relativePath);
        if ($imageBytes === null) {
            return null;
        }
        SandboxShellMCPPackage::requireViewableImageSize(strlen($imageBytes));
        SandboxShellMCPPackage::requireViewableImageFormat($imageBytes);
        /** @var SandboxImageRenditionsService $sandboxImageRenditionsService */
        $sandboxImageRenditionsService = DDDService::instance()->getService(SandboxImageRenditionsService::class);
        $sandboxImageRendition = $sandboxImageRenditionsService->renderForViewing($imageBytes, $maxEdgePixels);
        $toolResultImage = ToolResultImage::fromMcpImageContentPart([
            'type' => 'image',
            'data' => base64_encode($sandboxImageRendition->bytes),
            'mimeType' => $sandboxImageRendition->mimeType,
        ]);
        if ($toolResultImage === null) {
            throw new BadRequestException('the picture could not be prepared for the model');
        }
        return $toolResultImage;
    }

    /**
     * The path relative to /workspace (without `/workspace/`, `drive/`, `./`); null for an empty path, a path that
     * leaves the workspace or names the runner's own folder.
     */
    public static function findRelativeWorkspacePath(string $path): ?string
    {
        $relativePath = trim($path);
        foreach (static::PATH_PREFIXES as $pathPrefix) {
            if (str_starts_with($relativePath, $pathPrefix)) {
                $relativePath = substr($relativePath, strlen($pathPrefix));
            }
        }
        $relativePath = trim($relativePath, '/');
        $pathSegments = explode('/', $relativePath);
        if ($relativePath === '' || in_array('..', $pathSegments, true) || in_array(SandboxShellMCPPackage::RUNNER_FOLDER, $pathSegments, true)) {
            return null;
        }
        return $relativePath;
    }

    protected function getSandboxRunnerClientService(): SandboxRunnerClientService
    {
        /** @var SandboxRunnerClientService $sandboxRunnerClientService */
        $sandboxRunnerClientService = DDDService::instance()->getService(SandboxRunnerClientService::class);
        return $sandboxRunnerClientService;
    }
}
