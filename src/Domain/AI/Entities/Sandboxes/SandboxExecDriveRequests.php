<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Entities\Sandboxes;

use DDD\Domain\Base\Entities\ObjectSet;

/**
 * The drive requests a paused command waits on ({@see SandboxExecDriveRequest}), in the runner's order.
 *
 * @property SandboxExecDriveRequest[] $elements
 * @method SandboxExecDriveRequest|null first()
 * @method SandboxExecDriveRequest|null getByUniqueKey(string $uniqueKey)
 * @method SandboxExecDriveRequest[] getElements()
 */
class SandboxExecDriveRequests extends ObjectSet
{
    /**
     * @param mixed $wireRequests the runner's `requests` (a list of `{requestId, verb, payload}`); entries that are no
     *     object are skipped
     * @return static
     */
    public static function fromWireRequests(mixed $wireRequests): static
    {
        $sandboxExecDriveRequests = new static();
        foreach ((array)$wireRequests as $wireRequest) {
            if (is_array($wireRequest)) {
                $sandboxExecDriveRequest = SandboxExecDriveRequest::fromWireRequest($wireRequest);
                $sandboxExecDriveRequests->add($sandboxExecDriveRequest);
            }
        }
        return $sandboxExecDriveRequests;
    }

    /**
     * @return string[] the request ids, in order
     */
    public function getRequestIds(): array
    {
        $requestIds = [];
        foreach ($this->getElements() as $sandboxExecDriveRequest) {
            $requestIds[] = $sandboxExecDriveRequest->requestId;
        }
        return $requestIds;
    }
}
