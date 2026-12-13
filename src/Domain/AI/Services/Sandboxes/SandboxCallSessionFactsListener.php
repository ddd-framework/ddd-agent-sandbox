<?php

declare(strict_types=1);

namespace DDD\Domain\AI\Services\Sandboxes;

/**
 * Hears the session facts of the running workspace call the moment they change — right after a claim and right after
 * a restart on a new session ({@see SandboxWorkspacesService::setCallSessionFactsListener()}) — so a call that times
 * out afterwards has stored them already. Every notice carries the facts of the whole call so far (not a difference):
 * a listener that stores them replaces what it stored before.
 */
interface SandboxCallSessionFactsListener
{
    /**
     * @param bool $claimedSession the call claimed a session
     * @param bool $restartedSession the call lost its session and runs on a new one
     * @param int $claimMilliseconds the milliseconds the call's claims took, restore included
     */
    public function noteSessionFactsOfCall(bool $claimedSession, bool $restartedSession, int $claimMilliseconds): void;
}
