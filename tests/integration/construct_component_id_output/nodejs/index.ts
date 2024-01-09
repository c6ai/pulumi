// Copyright 2016-2020, Pulumi Corporation.  All rights reserved.

import { Component } from "./component";

const component = new Component("a", {
    id: "hello"
})

export const id = component.id
