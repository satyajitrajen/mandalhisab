<?php

namespace Tests\Feature;

use App\Enums\HandoverStatus;
use App\Enums\MemberRole;
use App\Models\CashHandover;
use App\Models\MandalMember;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Tests\Support\JwtAuth;
use Tests\TestCase;

/**
 * A collector sees their own handovers, and nobody else's.
 */
class CollectorHandoversTest extends TestCase
{
    use JwtAuth, RefreshDatabase;

    private array $ctx;

    private User $treasurer;

    private User $other;

    private string $list;

    protected function setUp(): void
    {
        parent::setUp();
        $this->ctx = $this->makeFestivalContext(MemberRole::COLLECTOR->value);
        $this->treasurer = $this->makeTreasurerOf($this->ctx);
        $this->other = User::factory()->create();
        MandalMember::create([
            'mandal_id' => $this->ctx['mandal']->id, 'user_id' => $this->other->id,
            'role' => 'COLLECTOR', 'is_default' => false, 'is_active' => true, 'joined_at' => now(),
        ]);
        $this->list = '/api/v1/festivals/'.$this->ctx['festival']->id.'/funds/handovers';
    }

    private function handover(User $from, float $amount): CashHandover
    {
        return CashHandover::create([
            'festival_id' => $this->ctx['festival']->id,
            'from_user_id' => $from->id,
            'to_user_id' => $this->treasurer->id,
            'amount' => $amount,
            'linked_entry_ids' => [],
            'linked_entries_count' => 0,
            'status' => HandoverStatus::PENDING_APPROVAL,
        ]);
    }

    public function test_each_person_sees_the_right_handovers_whoever_asks_first(): void
    {
        $mine = $this->handover($this->ctx['user'], 100);
        $this->handover($this->other, 200);

        // The treasurer goes first, so a shared cache would leak the whole list.
        $this->withHeaders($this->authHeaders($this->treasurer))->getJson($this->list)
            ->assertStatus(200)->assertJsonCount(2, 'data');
        $this->withHeaders($this->authHeaders($this->ctx['user']))->getJson($this->list)
            ->assertStatus(200)->assertJsonCount(1, 'data')->assertJsonPath('data.0.id', $mine->id);
        $this->withHeaders($this->authHeaders($this->other))->getJson($this->list)
            ->assertStatus(200)->assertJsonCount(1, 'data')->assertJsonPath('data.0.fromUserId', $this->other->id);
    }

    public function test_collector_opens_only_their_own_handover(): void
    {
        $this->withHeaders($this->authHeaders($this->ctx['user']));
        $this->getJson('/api/v1/funds/handovers/'.$this->handover($this->ctx['user'], 100)->id)->assertStatus(200);
        $this->getJson('/api/v1/funds/handovers/'.$this->handover($this->other, 200)->id)->assertStatus(403);
    }

    public function test_new_handover_shows_at_once_and_still_cannot_be_approved_by_its_sender(): void
    {
        $this->collectCash($this->ctx, $this->ctx['user'], 500);
        $this->withHeaders($this->authHeaders($this->ctx['user']));
        $this->getJson($this->list)->assertStatus(200)->assertJsonCount(0, 'data');

        // No PIN: a collector cannot set one.
        $id = $this->postJson($this->list, ['toUserId' => $this->treasurer->id, 'amount' => 300])
            ->assertStatus(201)->json('data.id');

        $this->getJson($this->list)->assertStatus(200)->assertJsonCount(1, 'data');
        $this->postJson("/api/v1/funds/handovers/$id/verify", ['approve' => true])->assertStatus(403);
    }
}
