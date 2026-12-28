<?php

namespace Tests\Unit;

use App\Support\FestivalTitle;
use PHPUnit\Framework\Attributes\DataProvider;
use PHPUnit\Framework\TestCase;

class FestivalTitleTest extends TestCase
{
    public static function titles(): array
    {
        return [
            'year added' => ['Ganeshotsav', '2026', 'Ganeshotsav 2026'],
            'year already there' => ['Ganeshotsav 2026', 2026, 'Ganeshotsav 2026'],
            'Marathi digits' => ['गणेशोत्सव २०२६', 2026, 'गणेशोत्सव २०२६'],
            'no year' => ['Navratri', null, 'Navratri'],
            'no name' => [null, '2026', '2026'],
        ];
    }

    #[DataProvider('titles')]
    public function test_the_year_appears_once(?string $name, string|int|null $year, string $title): void
    {
        $this->assertSame($title, FestivalTitle::of($name, $year));
    }
}
