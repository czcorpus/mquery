// Copyright 2026 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2026 Institute of the Czech National Corpus,
//
//	              Faculty of Arts, Charles University
//	 This file is part of MQUERY.
//
//	MQUERY is free software: you can redistribute it and/or modify
//	it under the terms of the GNU General Public License as published by
//	the Free Software Foundation, either version 3 of the License, or
//	(at your option) any later version.
//
//	MQUERY is distributed in the hope that it will be useful,
//	but WITHOUT ANY WARRANTY; without even the implied warranty of
//	MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
//	GNU General Public License for more details.
//
//	You should have received a copy of the GNU General Public License

package handlers

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSearchRange(t *testing.T) {
	cases := []struct {
		rangeType string
		left      int
		right     int
		expected  [2]int
	}{
		{"", 5, 5, [2]int{-5, 5}},
		{SrchRangeBoth, 3, 0, [2]int{-3, 0}},
		{SrchRangeBoth, 0, 2, [2]int{0, 2}},
		{SrchRangeLeft, 1, 5, [2]int{-1, -1}},
		{SrchRangeLeft, 3, 0, [2]int{-3, -1}},
		{SrchRangeRight, 5, 2, [2]int{1, 2}},
	}
	for _, c := range cases {
		ans, err := searchRange(c.rangeType, c.left, c.right)
		assert.NoError(t, err)
		assert.Equal(t, c.expected, ans, "%s %d %d", c.rangeType, c.left, c.right)
	}
}

func TestSearchRangeInvalid(t *testing.T) {
	cases := []struct {
		rangeType string
		left      int
		right     int
	}{
		{SrchRangeBoth, 0, 0},
		{SrchRangeBoth, -1, 3},
		{SrchRangeLeft, 0, 5},
		{SrchRangeRight, 5, 0},
		{"middle", 5, 5},
	}
	for _, c := range cases {
		_, err := searchRange(c.rangeType, c.left, c.right)
		assert.Error(t, err, "%s %d %d", c.rangeType, c.left, c.right)
	}
}
