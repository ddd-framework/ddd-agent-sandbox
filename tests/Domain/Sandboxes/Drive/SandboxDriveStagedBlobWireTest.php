<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Drive;

use DDD\Domain\AI\Services\Sandboxes\Agents\Drive\SandboxDriveWorkspaceStoreService;
use DDD\Domain\CloudDrive\Entities\Content\DriveRestoreGrant;
use DDD\Domain\CloudDrive\Entities\Uploads\DriveStagedBlobUpload;
use PHPUnit\Framework\TestCase;

/**
 * The runner's wire form of the drive service's byte routes (client 0.10): staged blobs go to I16 / I17 with the
 * working-copy token in `X-Drive-Token`, restore URLs carry the token in their fragment, I18 gets the ETag list only
 * when every part reported one.
 */
class SandboxDriveStagedBlobWireTest extends TestCase
{
    public function testAMultipartBlobBecomesOnePutPerPartWithTheTokenHeader(): void
    {
        $driveStagedBlobUpload = $this->buildStagedBlobUpload(25, 10);

        $runnerUploads = SandboxDriveWorkspaceStoreService::buildRunnerUploadsOfStagedBlob($driveStagedBlobUpload, 'abc', 'out/big.bin');

        self::assertCount(3, $runnerUploads);
        self::assertSame('http://drive.test/drive-content/workingCopies/blobs/9/parts/3', $runnerUploads[2]['url']);
        self::assertSame(20, $runnerUploads[2]['offset']);
        self::assertSame(5, $runnerUploads[2]['length']);
        self::assertSame(['X-Drive-Token' => 'token-9', 'Content-Type' => 'application/octet-stream'], (array)$runnerUploads[0]['headers']);
        self::assertSame((array)$runnerUploads[0]['headers'], (array)$runnerUploads[2]['headers']);
    }

    public function testASingleBlobIsOnePutToTheContentRoute(): void
    {
        $driveStagedBlobUpload = $this->buildStagedBlobUpload(5, 0);

        $runnerUploads = SandboxDriveWorkspaceStoreService::buildRunnerUploadsOfStagedBlob($driveStagedBlobUpload, 'abc', 'a.txt');

        self::assertCount(1, $runnerUploads);
        self::assertSame('http://drive.test/drive-content/workingCopies/blobs/9/content', $runnerUploads[0]['url']);
        self::assertArrayNotHasKey('offset', $runnerUploads[0]);
        // the bytes of a file: the service never reads them as a JSON body (a file holding only `12345` answered 500)
        self::assertSame('application/octet-stream', ((array)$runnerUploads[0]['headers'])['Content-Type']);
    }

    public function testTheEtagListGoesToCompletionOnlyWhenEveryPartReportedOne(): void
    {
        $driveStagedBlobUpload = $this->buildStagedBlobUpload(25, 10);

        self::assertNull(SandboxDriveWorkspaceStoreService::buildPartEtagList($driveStagedBlobUpload, [1 => 'e1', 3 => 'e3']));
        $uploadedParts = SandboxDriveWorkspaceStoreService::buildPartEtagList($driveStagedBlobUpload, [3 => 'e3', 1 => 'e1', 2 => 'e2']);
        self::assertNotNull($uploadedParts);
        $partsInOrder = [];
        foreach ($uploadedParts->getElements() as $uploadedPart) {
            $partsInOrder[] = [$uploadedPart->partNumber, $uploadedPart->etag];
        }
        self::assertSame([[1, 'e1'], [2, 'e2'], [3, 'e3']], $partsInOrder);
        self::assertNull(SandboxDriveWorkspaceStoreService::buildPartEtagList($this->buildStagedBlobUpload(5, 0), [1 => 'e1']));
    }

    public function testARestoreUrlCarriesItsTokenInTheFragment(): void
    {
        $driveRestoreGrant = new DriveRestoreGrant();
        $driveRestoreGrant->url = 'http://drive.test/drive-content/workingCopies/blobs/9';
        $driveRestoreGrant->workingCopyToken = 'a.b+c/d=';

        self::assertSame(
            'http://drive.test/drive-content/workingCopies/blobs/9#driveToken=a.b%2Bc%2Fd%3D',
            SandboxDriveWorkspaceStoreService::buildRunnerUrlOfRestoreGrant($driveRestoreGrant)
        );
    }

    protected function buildStagedBlobUpload(int $sizeBytes, int $partSizeBytes): DriveStagedBlobUpload
    {
        $driveStagedBlobUpload = new DriveStagedBlobUpload();
        $driveStagedBlobUpload->driveBlobId = 9;
        $driveStagedBlobUpload->sizeBytes = $sizeBytes;
        $driveStagedBlobUpload->workingCopyToken = 'token-9';
        $driveStagedBlobUpload->contentUrl = 'http://drive.test/drive-content/workingCopies/blobs/9/content';
        $driveStagedBlobUpload->partUrlPrefix = 'http://drive.test/drive-content/workingCopies/blobs/9/parts';
        if ($partSizeBytes > 0) {
            $driveStagedBlobUpload->isMultipart = true;
            $driveStagedBlobUpload->partSizeBytes = $partSizeBytes;
            $driveStagedBlobUpload->partCount = (int)ceil($sizeBytes / $partSizeBytes);
        }
        return $driveStagedBlobUpload;
    }
}
