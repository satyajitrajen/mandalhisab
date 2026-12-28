<?php

namespace Tests\Feature;

use App\Enums\MemberRole;
use App\Models\User;
use App\Models\VarganiEntry;
use App\Support\Rupees;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Tests\Support\JwtAuth;
use Tests\TestCase;

/**
 * Every page that shows money must show the same money.
 */
class ReportFiguresTest extends TestCase
{
    use JwtAuth, RefreshDatabase;

    private array $ctx;

    private string $base;

    protected function setUp(): void
    {
        parent::setUp();
        $this->ctx = $this->makeFestivalContext(MemberRole::TREASURER->value);
        $this->base = '/api/v1/festivals/'.$this->ctx['festival']->id;
        $this->withHeaders($this->authHeaders($this->ctx['user']));
    }

    private function income(array $extra): \Illuminate\Testing\TestResponse
    {
        return $this->postJson($this->base.'/other-income', [
            'title' => 'Advertisement', 'amount' => 700, 'date' => now()->toDateString(), ...$extra,
        ]);
    }

    public function test_cash_report_matches_cash_and_bank_and_shows_the_opening_balance(): void
    {
        $this->ctx['festival']->update(['opening_balance' => 5000]);
        $this->collectCash($this->ctx, $this->ctx['user'], 1500.50);
        $this->income([])->assertStatus(201);
        $this->income(['paymentMode' => 'UPI', 'amount' => 300])->assertStatus(201);

        $funds = $this->getJson($this->base.'/funds/summary')->assertStatus(200)->json('data');
        $report = $this->getJson($this->base.'/reports/cash')->assertStatus(200)->json('data');
        $rows = collect($report['rows'])->pluck('amount', 'code');

        $this->assertEquals(5000, $funds['openingBalance']);
        $this->assertEquals(5000, $rows['OPENING_BALANCE']);
        $this->assertEquals($funds['cashTreasurer'], $rows['CASH_TREASURER']);
        $this->assertEquals($funds['cashCollectors'], $rows['CASH_COLLECTORS']);
        $this->assertEquals($funds['bankBalance'], $rows['BANK']);
        $this->assertEquals($funds['upiBalance'], $rows['UPI']);
        $this->assertEquals(700, $rows['CASH_TREASURER']);
        $this->assertEquals(300, $rows['UPI']);

        $closing = $this->getJson($this->base.'/reports/final-hisab')->json('data.closingBalance');
        $this->assertEquals($closing, $report['totalAmount']);
        $this->assertEquals(7500.50, $report['totalAmount']);
    }

    public function test_other_income_refuses_an_unknown_payment_mode(): void
    {
        $this->income(['paymentMode' => 'GOLD'])->assertStatus(422);
    }

    public function test_expense_report_keeps_unpaid_bills_out_of_the_total(): void
    {
        foreach ([['PAID', 1000], ['PENDING', 250]] as [$status, $amount]) {
            $this->ctx['festival']->expenseEntries()->create([
                'mandal_id' => $this->ctx['mandal']->id,
                'title' => 'Flowers',
                'category' => \App\Enums\ExpenseCategory::cases()[0],
                'amount' => $amount,
                'date' => now()->toDateString(),
                'payment_mode' => 'CASH',
                'status' => $status,
                'paid_to' => 'Shop',
                'created_by_user_id' => $this->ctx['user']->id,
            ]);
        }

        $data = $this->getJson($this->base.'/reports/expenses')->assertStatus(200)->json('data');

        $this->assertEquals(1000, $data['totalAmount']);
        $this->assertEquals(250, $data['unpaidAmount']);
        $this->assertCount(1, $data['rows']);
        $this->assertSame('2 bills · ₹250 to be paid', $data['rows'][0]['pending']);
    }

    public function test_marathi_names_give_whole_letters_and_a_working_members_list(): void
    {
        $this->assertSame('गप', User::factory()->make(['full_name' => 'गणेश  पाटील'])->initials);
        $this->assertSame('RP', User::factory()->make(['full_name' => 'ravi patil more'])->initials);
        $this->assertSame('U', User::factory()->make(['full_name' => ' '])->initials);

        $this->ctx['user']->update(['full_name' => 'गणेश पाटील']);
        $this->getJson('/api/v1/mandals/'.$this->ctx['mandal']->id.'/members')->assertStatus(200);
    }

    public function test_cancelling_keeps_the_note_and_the_reason(): void
    {
        $this->collectCash($this->ctx, $this->ctx['user'], 501);
        $entry = VarganiEntry::firstOrFail();
        $entry->update(['notes' => str_repeat('अ', 240)]);

        $this->postJson($this->base.'/vargani/'.$entry->id.'/cancel', ['reason' => str_repeat('x', 201)])
            ->assertStatus(422);
        $this->postJson($this->base.'/vargani/'.$entry->id.'/cancel', ['reason' => 'Wrong amount'])
            ->assertStatus(200);

        $notes = $entry->fresh()->notes;
        $this->assertStringStartsWith('Cancelled: Wrong amount | अ', $notes);
        $this->assertSame(250, mb_strlen($notes));
    }

    public function test_amounts_are_grouped_the_indian_way(): void
    {
        $expected = [0 => '₹0', 999 => '₹999', 1000 => '₹1,000', 125000 => '₹1,25,000', 12345678 => '₹1,23,45,678'];
        foreach ($expected as $amount => $text) {
            $this->assertSame($text, Rupees::format($amount));
        }
        $this->assertSame('₹1,500.50', Rupees::format(1500.5));
        $this->assertSame('-₹2,00,000', Rupees::format(-200000));
        $this->assertSame('Rs. 1,00,000', Rupees::format(99999.999, 'Rs. '));
    }
}
